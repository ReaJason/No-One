using System;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;

/// <summary>
/// Loads the single net35 NoOneConnector.dll directly from raw bytes via Assembly.Load,
/// instantiates NoOneConnector without compile-time references, and verifies both
/// direct Equals(object[]) invocation and ASP.NET-style InputStream/OutputStream framing.
/// </summary>
public static class Program
{
    private static byte[] HexDecode(string hex)
    {
        byte[] data = new byte[hex.Length / 2];
        for (int i = 0; i < data.Length; i++)
        {
            data[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        }
        return data;
    }

    private static string HexEncode(byte[] data)
    {
        StringBuilder sb = new StringBuilder(data.Length * 2);
        for (int i = 0; i < data.Length; i++)
        {
            sb.Append(data[i].ToString("x2"));
        }
        return sb.ToString();
    }

    private static byte[] InvokeStreamStyle(object connector, byte[] inbound, int nowUnix)
    {
        byte[] copied;
        using (MemoryStream reqStream = new MemoryStream(inbound))
        using (MemoryStream bufStream = new MemoryStream())
        {
            reqStream.CopyTo(bufStream);
            copied = bufStream.ToArray();
        }
        byte[][] holder = new byte[1][];
        if (!connector.Equals(new object[] { copied, holder, nowUnix }) || holder[0] == null)
        {
            return null;
        }
        using (MemoryStream respStream = new MemoryStream())
        {
            respStream.Write(holder[0], 0, holder[0].Length);
            return respStream.ToArray();
        }
    }

    public static int Main(string[] args)
    {
        string dllPath = args[0];
        string fixturePath = args[1];
        string outPath = args[2];

        byte[] dllBytes = File.ReadAllBytes(dllPath);
        Assembly asm = Assembly.Load(dllBytes);
        using JsonDocument doc = JsonDocument.Parse(File.ReadAllText(fixturePath, Encoding.UTF8));
        JsonElement root = doc.RootElement;
        object connector = Activator.CreateInstance(asm.GetType("NoOneConnector", true), new object[] { HexDecode(root.GetProperty("psk_hex").GetString()) });
        int nowUnix = (int)root.GetProperty("timestamp_unix").GetUInt32();
        byte[] pingReq = HexDecode(root.GetProperty("ping_req_wire_hex").GetString());
        byte[] echoReq = HexDecode(root.GetProperty("echo_req_wire_hex").GetString());
        byte[] relayReq = HexDecode(root.GetProperty("relay_req_wire_hex").GetString());

        byte[][] holder = new byte[1][];

        // 1. Non-NNEP pass-through
        bool matchedNormal = connector.Equals(new object[] { Encoding.UTF8.GetBytes("hello standard http"), holder, nowUnix });
        bool passThroughOk = !matchedNormal && holder[0] == null;

        // 2. ping (ASP.NET-style Stream round-trip), echo, relay
        byte[] pingResp = InvokeStreamStyle(connector, pingReq, nowUnix);
        connector.Equals(new object[] { echoReq, holder, nowUnix });
        byte[] echoResp = holder[0];
        connector.Equals(new object[] { relayReq, holder, nowUnix });
        byte[] relayResp = holder[0];

        // 3. Tamper & replay checks
        byte[] tampered = (byte[])echoReq.Clone();
        tampered[16] ^= 0x01;
        bool tamperOk = !connector.Equals(new object[] { tampered, holder, nowUnix });
        bool replayOk = !connector.Equals(new object[] { echoReq, holder, nowUnix + 600 });

        // 4. Benchmark (200 full frames)
        Stopwatch sw = Stopwatch.StartNew();
        const int loops = 200;
        for (int i = 0; i < loops; i++)
        {
            if (!connector.Equals(new object[] { echoReq, holder, nowUnix }))
            {
                throw new InvalidOperationException("bench frame failed");
            }
        }
        sw.Stop();
        long avgMicros = (long)((sw.Elapsed.TotalMilliseconds * 1000.0) / loops);

        string runtimeName = RuntimeInformation.FrameworkDescription
            + " (Single net35 NoOneConnector.dll=" + dllBytes.Length + "B)";

        var output = new
        {
            runtime_name = runtimeName,
            pass_through_rejected = passThroughOk,
            tamper_rejected = tamperOk,
            replay_rejected = replayOk,
            ping_resp_wire_hex = HexEncode(pingResp),
            echo_resp_wire_hex = HexEncode(echoResp),
            relay_resp_wire_hex = HexEncode(relayResp),
            avg_op_micros = avgMicros
        };

        File.WriteAllText(outPath, JsonSerializer.Serialize(output, new JsonSerializerOptions { WriteIndented = true }), new UTF8Encoding(false));
        Console.WriteLine("Verified SINGLE net35 .dll (" + dllBytes.Length + " bytes) on " + runtimeName + ", avg=" + avgMicros + " us/round-trip");
        return 0;
    }
}
