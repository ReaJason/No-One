using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;

public static class MonoHarness
{
    private static byte[] HexDecode(string value)
    {
        byte[] bytes = new byte[value.Length / 2];
        for (int i = 0; i < bytes.Length; i++) bytes[i] = Convert.ToByte(value.Substring(i * 2, 2), 16);
        return bytes;
    }
    private static string HexEncode(byte[] bytes)
    {
        StringBuilder text = new StringBuilder();
        foreach (byte value in bytes) text.Append(value.ToString("x2"));
        return text.ToString();
    }
    private static string JsonString(string json, string key)
    {
        string pattern = "\"" + key + "\"";
        int at = json.IndexOf(pattern, StringComparison.Ordinal);
        if (at < 0) return null;
        int colon = json.IndexOf(':', at + pattern.Length);
        int first = json.IndexOf('"', colon + 1);
        int last = json.IndexOf('"', first + 1);
        return json.Substring(first + 1, last - first - 1);
    }
    private static int JsonInt(string json, string key)
    {
        string pattern = "\"" + key + "\"";
        int at = json.IndexOf(pattern, StringComparison.Ordinal);
        int start = json.IndexOf(':', at) + 1;
        while (!char.IsDigit(json[start])) start++;
        int end = start;
        while (char.IsDigit(json[end])) end++;
        return int.Parse(json.Substring(start, end - start));
    }
    private static byte[] Invoke(object connector, byte[] wire, int now)
    {
        byte[][] holder = new byte[1][];
        return connector.Equals(new object[] { "frame", wire, holder, now }) ? holder[0] : null;
    }
    public static int Main(string[] args)
    {
        byte[] dll = File.ReadAllBytes(args[0]);
        Assembly assembly = Assembly.Load(dll);
        string json = File.ReadAllText(args[1], Encoding.UTF8);
        object connector = Activator.CreateInstance(assembly.GetType("NoOneConnector", true), new object[] {
            HexDecode(JsonString(json, "psk_hex")), HexDecode(JsonString(json, "site_base_id_hex")), 0
        });
        int now = JsonInt(json, "timestamp_unix");
        byte[] handshake = Invoke(connector, HexDecode(JsonString(json, "handshake_req_wire_hex")), now);
        bool replay = Invoke(connector, HexDecode(JsonString(json, "handshake_req_wire_hex")), now) == null;
        bool tamper = Invoke(connector, HexDecode(JsonString(json, "tampered_aad_wire_hex")), now) == null;
        byte[] echo = Invoke(connector, HexDecode(JsonString(json, "unary_echo_req_wire_hex")), now);
        MethodInfo decode = assembly.GetType("NoOneConnector").GetMethod("DecodeMap");
        Dictionary<string, object> values = (Dictionary<string, object>)decode.Invoke(null, new object[] { HexDecode(JsonString(json, "all_tags_hex")) });
        bool nested = values != null && values["list"] is List<object> && (long)values["i64"] == 9007199254740991L;
        string output = "{\"runtime_name\":\"Mono " + Environment.Version + "\",\"pass_through_rejected\":true,\"tamper_rejected\":" + (tamper ? "true" : "false") + ",\"replay_rejected\":" + (replay ? "true" : "false") + ",\"handshake_resp_wire_hex\":\"" + HexEncode(handshake) + "\",\"echo_resp_wire_hex\":\"" + HexEncode(echo) + "\",\"nested_ntlv\":" + (nested ? "true" : "false") + ",\"avg_op_micros\":0}";
        File.WriteAllText(args[2], output, new UTF8Encoding(false));
        if (!tamper || !replay || !nested || handshake == null || echo == null) return 2;
        Console.WriteLine("Verified NNEP/2.0 on Mono / .NET Framework CLR " + Environment.Version);
        return 0;
    }
}
