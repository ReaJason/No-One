using System;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Text;

/// <summary>
/// C# 3.0 harness for Mono / .NET Framework 3.5-4.x runtimes (zero external JSON dependencies).
/// Loads dist/NoOneConnector.dll via Assembly.Load and verifies all fixture cases.
/// </summary>
public static class MonoHarness
{
    private static byte[] HexDecode(string s)
    {
        byte[] b = new byte[s.Length / 2];
        for (int i = 0; i < b.Length; i++) b[i] = Convert.ToByte(s.Substring(i * 2, 2), 16);
        return b;
    }

    private static string HexEncode(byte[] b)
    {
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2"));
        return sb.ToString();
    }

    private static string ExtractJsonString(string json, string key)
    {
        string pat = "\"" + key + "\"";
        int idx = json.IndexOf(pat);
        int colon = json.IndexOf(':', idx + pat.Length);
        int q1 = json.IndexOf('"', colon + 1);
        int q2 = json.IndexOf('"', q1 + 1);
        return json.Substring(q1 + 1, q2 - q1 - 1);
    }

    private static int ExtractJsonInt(string json, string key)
    {
        string pat = "\"" + key + "\"";
        int idx = json.IndexOf(pat);
        int colon = json.IndexOf(':', idx + pat.Length);
        int i = colon + 1;
        while (i < json.Length && !Char.IsDigit(json[i])) i++;
        int start = i;
        while (i < json.Length && Char.IsDigit(json[i])) i++;
        return (int)UInt32.Parse(json.Substring(start, i - start));
    }

    public static int Main(string[] args)
    {
        string dllPath = args[0];
        string fixturePath = args[1];
        string outPath = args[2];

        byte[] dllBytes = File.ReadAllBytes(dllPath);
        Assembly asm = Assembly.Load(dllBytes);
        string json = File.ReadAllText(fixturePath, Encoding.UTF8);
        object connector = Activator.CreateInstance(asm.GetType("NoOneConnector", true), new object[] { HexDecode(ExtractJsonString(json, "psk_hex")) });
        int nowUnix = ExtractJsonInt(json, "timestamp_unix");
        byte[] pingReq = HexDecode(ExtractJsonString(json, "ping_req_wire_hex"));
        byte[] echoReq = HexDecode(ExtractJsonString(json, "echo_req_wire_hex"));
        byte[] relayReq = HexDecode(ExtractJsonString(json, "relay_req_wire_hex"));

        byte[][] holder = new byte[1][];
        bool passThroughOk = !connector.Equals(new object[] { Encoding.UTF8.GetBytes("hello standard http"), holder, nowUnix }) && holder[0] == null;

        connector.Equals(new object[] { pingReq, holder, nowUnix });
        byte[] pingResp = holder[0];
        connector.Equals(new object[] { echoReq, holder, nowUnix });
        byte[] echoResp = holder[0];
        connector.Equals(new object[] { relayReq, holder, nowUnix });
        byte[] relayResp = holder[0];

        byte[] tampered = (byte[])echoReq.Clone();
        tampered[16] ^= 0x01;
        bool tamperOk = !connector.Equals(new object[] { tampered, holder, nowUnix });
        bool replayOk = !connector.Equals(new object[] { echoReq, holder, nowUnix + 600 });

        Stopwatch sw = Stopwatch.StartNew();
        int loops = 200;
        for (int i = 0; i < loops; i++)
        {
            if (!connector.Equals(new object[] { echoReq, holder, nowUnix })) return 2;
        }
        sw.Stop();
        long avgMicros = (long)((sw.Elapsed.TotalMilliseconds * 1000.0) / loops);

        string runtimeName = "Mono/.NET Framework Compat CLR " + Environment.Version.ToString()
            + " (Single net35 NoOneConnector.dll=" + dllBytes.Length + "B)";
        StringBuilder sb = new StringBuilder();
        sb.Append("{\n")
          .Append("  \"runtime_name\": \"").Append(runtimeName).Append("\",\n")
          .Append("  \"pass_through_rejected\": ").Append(passThroughOk ? "true" : "false").Append(",\n")
          .Append("  \"tamper_rejected\": ").Append(tamperOk ? "true" : "false").Append(",\n")
          .Append("  \"replay_rejected\": ").Append(replayOk ? "true" : "false").Append(",\n")
          .Append("  \"ping_resp_wire_hex\": \"").Append(HexEncode(pingResp)).Append("\",\n")
          .Append("  \"echo_resp_wire_hex\": \"").Append(HexEncode(echoResp)).Append("\",\n")
          .Append("  \"relay_resp_wire_hex\": \"").Append(HexEncode(relayResp)).Append("\",\n")
          .Append("  \"avg_op_micros\": ").Append(avgMicros).Append("\n")
          .Append("}\n");

        File.WriteAllText(outPath, sb.ToString(), new UTF8Encoding(false));
        Console.WriteLine("Verified SINGLE net35 .dll (" + dllBytes.Length + " bytes) on " + runtimeName + ", avg=" + avgMicros + " us/round-trip");
        return 0;
    }
}
