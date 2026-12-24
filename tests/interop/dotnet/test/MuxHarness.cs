using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

public sealed class MuxSink
{
    public readonly List<byte[]> Frames = new List<byte[]>();
    public readonly object Sync = new object();
    public bool SessionMode;
    public bool EOF;
    public override bool Equals(object value)
    {
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        if (args[0] as string == "mux_eof") { EOF = true; return true; }
        if (args[0] as string == "mux_write")
        {
            byte[] batch = (byte[])args[1];
            lock (Sync)
            {
                if (!SessionMode)
                {
                    Frames.Add(batch);
                }
                else
                {
                    int off = 0;
                    while (off + 9 <= batch.Length)
                    {
                        int plen = (int)TestWire.R32(batch, off + 5);
                        int flen = 25 + plen;
                        if (off + flen > batch.Length) break;
                        Frames.Add(batch[off..(off + flen)]);
                        off += flen;
                    }
                }
                Monitor.PulseAll(Sync);
            }
            return true;
        }
        return false;
    }
    public byte[] WaitFrame(int index, int timeoutMs = 5000)
    {
        DateTime deadline = DateTime.UtcNow.AddMilliseconds(timeoutMs);
        lock (Sync)
        {
            while (Frames.Count <= index)
            {
                int rem = (int)(deadline - DateTime.UtcNow).TotalMilliseconds;
                if (rem <= 0) throw new TimeoutException("timed out waiting for frame " + index);
                Monitor.Wait(Sync, rem);
            }
            return Frames[index];
        }
    }
    public override int GetHashCode() { return Frames.Count; }
}

public static class MuxHarness
{
    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static TestWire.SessionCodec OpenSession(object connector, MethodInfo encode, MethodInfo decode, out string channel, out MuxSink sink)
    {
        object[] id = new object[1];
        sink = new MuxSink();
        Require(connector.Equals(new object[] { "mux_open", "websocket", id, sink }), "mux_open");
        channel = (string)id[0];
        byte[] clientSalt = new byte[16];
        RandomNumberGenerator.Fill(clientSalt);
        byte suite = TestWire.DefaultSuite(connector);
        var openReq = new Dictionary<string, object> { { "op", "session_open" }, { "suites", new byte[] { 1, 2 } }, { "client_salt", clientSalt } };
        byte[] openWire = TestWire.Pack(connector, 1, (byte[])encode.Invoke(null, new object[] { openReq }), 0, suite);
        Require(connector.Equals(new object[] { "mux_feed", channel, openWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() }), "session_open feed");
        byte[] respWire = sink.WaitFrame(0);
        var resp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, respWire, 1) });
        Require((string)resp["status"] == "ok", "session_open status");
        byte negotiated = (byte)Convert.ToInt32(resp["suite"]);
        Require(negotiated == suite, "negotiated suite mismatch: got " + negotiated + " want " + suite);
        lock (sink.Sync) { sink.SessionMode = true; sink.Frames.Clear(); }
        return new TestWire.SessionCodec(connector, negotiated, clientSalt, (byte[])resp["server_salt"]);
    }

    private static bool Feed(object connector, string channel, byte[] wire)
    {
        return connector.Equals(new object[] { "mux_feed", channel, wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
    }

    private static void VerifyMuxHelloPolicyAndTunnel(object connector, MethodInfo encode, MethodInfo decode)
    {
        var codec = OpenSession(connector, encode, decode, out string channel, out MuxSink sink);
        try
        {
            // 1. MUX_HELLO (29B)
            byte[] hello = new byte[29];
            TestWire.W16(hello, 0, 4);
            hello[2] = 0;
            TestWire.W16(hello, 3, 0x001F);
            TestWire.W16(hello, 5, 128);
            TestWire.W16(hello, 7, 8);
            TestWire.W16(hello, 9, 64);
            TestWire.W32(hello, 11, 524288);
            TestWire.W32(hello, 15, 4194304);
            TestWire.W32(hello, 19, 67108864);
            TestWire.W16(hello, 23, 16);
            TestWire.W32(hello, 25, 65536);
            Require(Feed(connector, channel, codec.Seal(1, 0, hello)), "MUX_HELLO feed");
            byte[] helloResp = codec.Open(sink.WaitFrame(0), out int m, out int f, out uint sid);
            Require(m == 1 && (f & 1) != 0 && sid == 0 && helloResp.Length == 29 && TestWire.R16(helloResp, 0) == 4, "MUX_HELLO response");

            // 2. StreamID=0 UnaryRPC with 4B ReqID
            byte[] pingNtlv = (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "op", "ping" } } });
            byte[] rpcReq = new byte[4 + pingNtlv.Length];
            TestWire.W32(rpcReq, 0, 0x11223344);
            Buffer.BlockCopy(pingNtlv, 0, rpcReq, 4, pingNtlv.Length);
            Require(Feed(connector, channel, codec.Seal(0, 0, rpcReq)), "Stream0 RPC feed");
            byte[] rpcResp = codec.Open(sink.WaitFrame(1), out m, out f, out sid);
            Require(m == 0 && sid == 0 && TestWire.R32(rpcResp, 0) == 0x11223344, "Stream0 RPC ReqID");
            var pong = (Dictionary<string, object>)decode.Invoke(null, new object[] { rpcResp[4..] });
            Require((string)pong["pong"] == "1", "Stream0 RPC pong");

            // 3. POLICY_SYNC: epoch=7, deny 127.0.0.2/32, allow loopback
            using var ms = new MemoryStream();
            void W16s(ushort v) { ms.WriteByte((byte)(v >> 8)); ms.WriteByte((byte)v); }
            W16s(7); // epoch
            W16s(0); // allowV4
            W16s(1); ms.Write(new byte[] { 127, 0, 0, 2, 32 }); // denyV4 127.0.0.2/32
            W16s(0); W16s(0); W16s(0); W16s(0);
            ms.WriteByte(0); // PolicyFlags
            Require(Feed(connector, channel, codec.Seal(8, 0, ms.ToArray())), "POLICY_SYNC feed");
            byte[] policyAck = codec.Open(sink.WaitFrame(2), out m, out f, out sid);
            Require(m == 8 && sid == 0 && policyAck.Length == 2 && TestWire.R16(policyAck, 0) == 7, "POLICY_SYNC ack");

            // 4. PolicyEpoch mismatch -> RESET(0x0016), session stays alive!
            Require(Feed(connector, channel, codec.Seal(2, 1, TestWire.BuildTunnelOpen("127.0.0.1", 80, 4, 6))), "epoch mismatch open");
            byte[] resetEpoch = codec.Open(sink.WaitFrame(3), out m, out f, out sid);
            Require(m == 6 && (f & 0x04) != 0 && sid == 1 && TestWire.R16(resetEpoch, 0) == 0x0016, "RESET(0x0016) expected");

            // 5. Policy deny -> RESET(0x0004)
            Require(Feed(connector, channel, codec.Seal(2, 3, TestWire.BuildTunnelOpen("127.0.0.2", 80, 4, 7))), "denied tunnel open");
            byte[] resetDeny = codec.Open(sink.WaitFrame(4), out m, out f, out sid);
            Require(m == 6 && (f & 0x04) != 0 && sid == 3 && TestWire.R16(resetDeny, 0) == 0x0004, "RESET(0x0004) expected");

            // 6. Real loopback TCP echo server tunnel dial + half-close!
            using var listener = new TcpListener(IPAddress.Loopback, 0);
            listener.Start();
            int port = ((IPEndPoint)listener.LocalEndpoint).Port;
            Task echoServer = Task.Run(async () =>
            {
                using TcpClient client = await listener.AcceptTcpClientAsync();
                using NetworkStream ns = client.GetStream();
                byte[] buf = new byte[4096];
                int n;
                while ((n = await ns.ReadAsync(buf, 0, buf.Length)) > 0) await ns.WriteAsync(buf, 0, n);
            });

            Require(Feed(connector, channel, codec.Seal(2, 5, TestWire.BuildTunnelOpen("127.0.0.1", (ushort)port, 4, 7))), "tunnel open");
            byte[] openAck = codec.Open(sink.WaitFrame(5), out m, out f, out sid);
            Require(m == 2 && (f & 1) != 0 && sid == 5 && openAck.Length == 0, "tunnel 0B open ACK");

            byte[] msg = Encoding.UTF8.GetBytes("hello-nnep4-tunnel");
            Require(Feed(connector, channel, codec.Seal(3, 5, msg, 0x02)), "tunnel data + FIN");
            byte[] echoed = codec.Open(sink.WaitFrame(6), out m, out f, out sid);
            Require(m == 3 && sid == 5 && echoed.SequenceEqual(msg), "tunnel echoed bytes");
            codec.Open(sink.WaitFrame(7), out m, out f, out sid);
            Require(m == 5 && (f & 0x02) != 0 && sid == 5, "tunnel EOF FIN");
            Require(echoServer.Wait(5000), "echo server did not finish");
        }
        finally
        {
            connector.Equals(new object[] { "mux_close", channel });
        }
    }

    public static int Main(string[] args)
    {
        Assembly loaded = Assembly.Load(File.ReadAllBytes(args[0]));
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(0x40 + i);
        byte[] site = new byte[12];
        for (int i = 0; i < site.Length; i++) site[i] = (byte)(0x80 + i);
        object connector = Activator.CreateInstance(loaded.GetType("NoOneConnector", true), new object[] { psk, site, 7 });
        MethodInfo encode = loaded.GetType("NoOneConnector").GetMethod("EncodeMap");
        MethodInfo decode = loaded.GetType("NoOneConnector").GetMethod("DecodeMap");

        byte[] muxBytes = File.ReadAllBytes(args[2]);
        byte[] muxDigest = SHA256.HashData(muxBytes);
        var stage = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", muxBytes }, { "mux_sha256", muxDigest } };
        byte[] stageWire = TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { stage }));
        byte[] stageResp = (byte[])loaded.GetType("NoOneConnector").GetMethod("HandleInboundFrame").Invoke(connector, new object[] { stageWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        var stageResult = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, stageResp, 0) });
        Require((string)stageResult["status"] == "ok", "transport_stage failed");

        VerifyMuxHelloPolicyAndTunnel(connector, encode, decode);

        // Verify download, upload, echo over 25B frames
        var codec = OpenSession(connector, encode, decode, out string ch, out MuxSink sink);
        string temp = Path.Combine(Path.GetTempPath(), "noone-dotnet-mux-" + Guid.NewGuid().ToString("N") + ".bin");
        byte[] sample = new byte[1024];
        for (int i = 0; i < sample.Length; i++) sample[i] = (byte)(i * 13);
        File.WriteAllBytes(temp, sample);
        try
        {
            byte[] dlArgs = (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "path", temp } } });
            Require(Feed(connector, ch, codec.Seal(2, 1, TestWire.BuildGenericOpen("fs.download", dlArgs))), "fs.download open");
            byte[] data = codec.Open(sink.WaitFrame(0), out int m, out int f, out uint sid);
            Require(m == 3 && sid == 1 && data.SequenceEqual(sample), "fs.download payload");
            codec.Open(sink.WaitFrame(1), out m, out f, out sid);
            Require(m == 5 && (f & 0x02) != 0 && sid == 1, "fs.download FIN");

            // Tampered 25B frame closes session
            byte[] bad = codec.Seal(7, 0, new byte[0]);
            bad[bad.Length - 1] ^= 0xFF;
            Require(!Feed(connector, ch, bad) && sink.EOF, "tampered 25B frame closes session");
            Console.WriteLine("Verified NNEP/4.0 mux session_open, 25B frames, MUX_HELLO, POLICY_SYNC, Stream0 RPC, loopback tunnel and fs.download");
            return 0;
        }
        finally
        {
            connector.Equals(new object[] { "mux_close", ch });
            if (File.Exists(temp)) File.Delete(temp);
        }
    }
}
