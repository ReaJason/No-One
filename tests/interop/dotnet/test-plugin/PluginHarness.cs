using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Text.Json;

public static class PluginHarnessProgram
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
        for (int i = 0; i < data.Length; i++) sb.Append(data[i].ToString("x2"));
        return sb.ToString();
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

        var responses = new Dictionary<string, string>();
        byte[][] holder = new byte[1][];
        foreach (JsonElement step in root.GetProperty("steps").EnumerateArray())
        {
            string name = step.GetProperty("name").GetString();
            byte[] req = HexDecode(step.GetProperty("wire_hex").GetString());
            holder[0] = null;
            if (!connector.Equals(new object[] { req, holder, nowUnix }) || holder[0] == null)
            {
                Console.Error.WriteLine("Connector returned null for step " + name);
                return 1;
            }
            responses[name] = HexEncode(holder[0]);
        }

        string rtName = RuntimeInformation.FrameworkDescription + " (NoOneConnector.dll=" + dllBytes.Length + "B)";
        var output = new { runtime_name = rtName, responses = responses };
        File.WriteAllText(outPath, JsonSerializer.Serialize(output, new JsonSerializerOptions { WriteIndented = true }), new UTF8Encoding(false));
        Console.WriteLine("Verified P0 plugin suite on " + rtName + " (" + responses.Count + " steps)");
        return 0;
    }
}
