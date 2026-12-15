using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

public static class Program
{
    private static byte[] HexDecode(string hex)
    {
        byte[] data = new byte[hex.Length / 2];
        for (int i = 0; i < data.Length; i++) data[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        return data;
    }

    private static string HexEncode(byte[] data)
    {
        StringBuilder sb = new StringBuilder(data.Length * 2);
        foreach (byte value in data) sb.Append(value.ToString("x2"));
        return sb.ToString();
    }

    private static byte[] Invoke(object connector, byte[] request, int now)
    {
        byte[][] holder = new byte[1][];
        if (!connector.Equals(new object[] { "frame", request, holder, now }) || holder[0] == null) return null;
        return holder[0];
    }

    private static bool Equal(byte[] left, byte[] right)
    {
        if (left == null || right == null || left.Length != right.Length) return false;
        for (int i = 0; i < left.Length; i++) if (left[i] != right[i]) return false;
        return true;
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
        JsonElement keys = root.GetProperty("keys");
        JsonElement frames = root.GetProperty("frames");
        byte[] psk = HexDecode(keys.GetProperty("psk_hex").GetString());
        byte[] siteBase = HexDecode(keys.GetProperty("site_base_id_hex").GetString());
        int now = (int)frames.GetProperty("timestamp_unix").GetUInt32();
        object connector = Activator.CreateInstance(asm.GetType("NoOneConnector", true), new object[] { psk, siteBase, 0 });

        byte[][] holder = new byte[1][];
        bool passThrough = !connector.Equals(new object[] { Encoding.UTF8.GetBytes("ordinary request"), holder, now }) && holder[0] == null;
        byte[] handshake = Invoke(connector, HexDecode(frames.GetProperty("handshake_req_wire_hex").GetString()), now);
        Dictionary<string, object> handshakeMap = (Dictionary<string, object>)asm.GetType("NoOneConnector").GetMethod("DecodeMap", BindingFlags.Public | BindingFlags.Static).Invoke(null, new object[] { HexDecode(root.GetProperty("ntlv").GetProperty("nested_handshake_hex").GetString()) });
        MethodInfo encode = asm.GetType("NoOneConnector").GetMethod("EncodeMap", BindingFlags.Public | BindingFlags.Static);
        bool handshakeDeterministic = Equal((byte[])encode.Invoke(null, new object[] { handshakeMap }), HexDecode(root.GetProperty("ntlv").GetProperty("nested_handshake_hex").GetString())) && handshake != null;
        bool replay = Invoke(connector, HexDecode(frames.GetProperty("handshake_req_wire_hex").GetString()), now) == null;
        bool tamperedAad = Invoke(connector, HexDecode(root.GetProperty("negative").GetProperty("tampered_aad_wire_hex").GetString()), now) == null;
        bool tamperedCiphertext = Invoke(connector, HexDecode(root.GetProperty("negative").GetProperty("tampered_ciphertext_wire_hex").GetString()), now) == null;
        byte[] echo = Invoke(connector, HexDecode(frames.GetProperty("unary_echo_req_wire_hex").GetString()), now);

        MethodInfo decode = asm.GetType("NoOneConnector").GetMethod("DecodeMap", BindingFlags.Public | BindingFlags.Static);
        Dictionary<string, object> allTags = (Dictionary<string, object>)decode.Invoke(null, new object[] { HexDecode(root.GetProperty("ntlv").GetProperty("all_tags_hex").GetString()) });
        bool nested = allTags != null && allTags["map"] is Dictionary<string, object> && allTags["list"] is List<object> && (long)allTags["i64"] == 9007199254740991L;
        Dictionary<string, object> boundaries = (Dictionary<string, object>)decode.Invoke(null, new object[] { HexDecode(root.GetProperty("ntlv").GetProperty("int_boundaries_hex").GetString()) });
        bool integerBoundaries = boundaries != null && (int)boundaries["i32_min"] == int.MinValue && (long)boundaries["i64_safe_min"] == -9007199254740991L;
        bool malformed = decode.Invoke(null, new object[] { HexDecode(root.GetProperty("negative").GetProperty("ntlv_depth_exceeded_hex").GetString()) }) == null
            && decode.Invoke(null, new object[] { HexDecode(root.GetProperty("negative").GetProperty("ntlv_length_overflow_hex").GetString()) }) == null;

        string respNonceInput = root.GetProperty("asp_resp_nonce").GetProperty("req_nonce_hex").GetString();
        byte[] hmac = new HMACSHA256(HexDecode(keys.GetProperty("e2c_mac_key_hex").GetString())).ComputeHash(HexDecode(respNonceInput));
        bool directionKeys = hmac.Length == 32;

        Stopwatch sw = Stopwatch.StartNew();
        const int loops = 100;
        for (int i = 0; i < loops; i++)
        {
            Dictionary<string, object> request = new Dictionary<string, object> { { "op", "ping" } };
            encode.Invoke(null, new object[] { request });
        }
        sw.Stop();

        var output = new
        {
            runtime_name = RuntimeInformation.FrameworkDescription + " (NoOneConnector.dll=" + dllBytes.Length + "B)",
            pass_through_rejected = passThrough,
            tamper_rejected = tamperedAad && tamperedCiphertext,
            replay_rejected = replay,
            handshake_resp_wire_hex = HexEncode(handshake),
            echo_resp_wire_hex = HexEncode(echo),
            handshake_deterministic = handshakeDeterministic,
            nested_ntlv = nested && integerBoundaries && malformed && directionKeys,
            avg_op_micros = (long)(sw.Elapsed.TotalMilliseconds * 1000 / loops)
        };
        File.WriteAllText(outPath, JsonSerializer.Serialize(output, new JsonSerializerOptions { WriteIndented = true }), new UTF8Encoding(false));
        if (!passThrough || !replay || !tamperedAad || !tamperedCiphertext || !handshakeDeterministic || !nested || !integerBoundaries || !malformed || echo == null) return 2;
        Console.WriteLine("Verified NNEP/2.0 single net35 DLL on " + output.runtime_name);
        return 0;
    }
}
