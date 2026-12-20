using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;

public static class PluginLifecycleHarness
{
    private static Type connectorType;
    private static object connector;
    private static MethodInfo invoke;
    private static MethodInfo decode;
    private static MethodInfo encode;

    private static Dictionary<string, object> RoundTrip(Dictionary<string, object> request)
    {
        byte[] plain = (byte[])encode.Invoke(null, new object[] { request });
        byte[] wire = TestWire.Pack(connector, 0, plain, 0, 0);
        byte[] response = (byte[])invoke.Invoke(connector, new object[] { wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        if (response == null) throw new InvalidOperationException("connector returned no response");
        return (Dictionary<string, object>)decode.Invoke(null, new object[] { Decrypt(response) });
    }

    public static int Main(string[] args)
    {
        Assembly assembly = Assembly.Load(File.ReadAllBytes(args[0]));
        connectorType = assembly.GetType("NoOneConnector", true);
        connector = Activator.CreateInstance(connectorType, new object[] { new byte[32] });
        invoke = connectorType.GetMethod("HandleInboundFrame");
        decode = connectorType.GetMethod("DecodeMap");
        encode = connectorType.GetMethod("EncodeMap");
        byte[] first = File.ReadAllBytes(args[1]);
        var load = new Dictionary<string, object>();
        load["op"] = "plugin_load";
        load["plugin_id"] = "kv.echo";
        load["plugin_ver"] = "1.0.0";
        load["payload"] = first;
        load["sha256"] = SHA256.Create().ComputeHash(first);
        var result = RoundTrip(load);
        if ((string)result["status"] != "ok") { Console.Error.WriteLine(result["error"]); return 3; }

        var nested = new Dictionary<string, object>();
        nested["n"] = 9007199254740991L;
        nested["list"] = new List<object> { true, new byte[] { 0, 255 } };
        var exec = new Dictionary<string, object>();
        exec["op"] = "plugin_exec";
        exec["plugin_id"] = "kv.echo";
        exec["plugin_ver"] = "1.0.0";
        exec["args"] = new Dictionary<string, object> { { "msg", "hello" }, { "nested", nested } };
        result = RoundTrip(exec);
        var data = (Dictionary<string, object>)result["data"];
        var echoed = (Dictionary<string, object>)data["nested"];
        if ((string)data["ver"] != "1.0" || (int)data["invocations"] != 1 || (long)echoed["n"] != 9007199254740991L) return 4;

        exec["plugin_ver"] = "2.0.0";
        exec["payload"] = File.ReadAllBytes(args[2]);
        exec["cache"] = true;
        result = RoundTrip(exec);
        if ((string)((Dictionary<string, object>)result["data"])["ver"] != "2.0") return 5;
        exec["args"] = new Dictionary<string, object> { { "binary", new byte[] { 0, 0xff, 0x80, 0x41 } } };
        result = RoundTrip(exec);
        object binaryData = ((Dictionary<string, object>)result["data"])["data"];
        if (!(binaryData is byte[]) || !((byte[])binaryData).AsSpan().SequenceEqual(new byte[] { 0, 0xff, 0x80, 0x41 }))
        {
            Console.Error.WriteLine("binary plugin data was coerced: " + (binaryData == null ? "null" : binaryData.GetType().FullName));
            return 10;
        }
        exec["args"] = new Dictionary<string, object> { { "throw", true } };
        result = RoundTrip(exec);
        if ((string)result["status"] != "error" || (string)result["error_code"] != "exec_failed" || ((string)result["error_detail"]).IndexOf("regression dispatch exception", StringComparison.Ordinal) < 0)
        {
            Console.Error.WriteLine("dispatch exception was not bounded: status=" + result["status"] + " code=" + result["error_code"] + " detail=" + result["error_detail"]);
            return 13;
        }
        exec["args"] = new Dictionary<string, object> { { "msg", "hello" } };
        var cached = PluginList();
        if (cached.Count != 2 || !cached.Contains("kv.echo@1.0.0") || !cached.Contains("kv.echo@2.0.0"))
        {
            Console.Error.WriteLine("cache keys count=" + cached.Count + " v1=" + cached.Contains("kv.echo@1.0.0") + " v2=" + cached.Contains("kv.echo@2.0.0"));
            return 11;
        }
        exec.Remove("payload");
        result = RoundTrip(exec);
        if ((int)((Dictionary<string, object>)result["data"])["invocations"] != 4)
        {
            Console.Error.WriteLine("versioned cache lookup did not preserve the v2 instance: " + ((Dictionary<string, object>)result["data"])["invocations"]);
            return 6;
        }
        exec["plugin_ver"] = "1.0.0";
        exec["cache"] = false;
        result = RoundTrip(exec);
        if ((int)((Dictionary<string, object>)result["data"])["invocations"] != 2)
        {
            Console.Error.WriteLine("LRU hit did not preserve the v1 plugin instance: " + ((Dictionary<string, object>)result["data"])["invocations"]);
            return 12;
        }
        exec.Remove("cache");
        for (int i = 0; i < 14; i++)
        {
            var fillerLoad = new Dictionary<string, object>();
            fillerLoad["op"] = "plugin_load";
            fillerLoad["plugin_id"] = "cache.fill" + i.ToString("00");
            fillerLoad["plugin_ver"] = "1.0.0";
            fillerLoad["payload"] = first;
            result = RoundTrip(fillerLoad);
            if ((string)result["status"] != "ok") { Console.Error.WriteLine("LRU filler load failed: " + result["error"]); return 14; }
        }
        result = RoundTrip(exec);
        if ((string)result["status"] != "ok") return 15;
        foreach (string id in new string[] { "cache.insert_b", "cache.insert_c" })
        {
            var capacityLoad = new Dictionary<string, object>();
            capacityLoad["op"] = "plugin_load";
            capacityLoad["plugin_id"] = id;
            capacityLoad["plugin_ver"] = "1.0.0";
            capacityLoad["payload"] = first;
            result = RoundTrip(capacityLoad);
            if ((string)result["status"] != "ok") { Console.Error.WriteLine("LRU capacity load failed: " + result["error"]); return 16; }
        }
        var lruKeys = PluginList();
        if (lruKeys.Count != 16 || !lruKeys.Contains("kv.echo@1.0.0") || !lruKeys.Contains("cache.insert_b@1.0.0") || !lruKeys.Contains("cache.insert_c@1.0.0") || lruKeys.Contains("kv.echo@2.0.0") || lruKeys.Contains("cache.fill00@1.0.0") || lruKeys[0] != "cache.fill01@1.0.0" || lruKeys[14] != "cache.insert_b@1.0.0" || lruKeys[15] != "cache.insert_c@1.0.0")
        {
            Console.Error.WriteLine("LRU access/insertion eviction order mismatch: " + string.Join(",", lruKeys.ToArray()));
            return 17;
        }
        result = RoundTrip(new Dictionary<string, object> { { "op", "plugin_unload" }, { "plugin_id", "kv.echo" } });
        if ((string)result["status"] != "ok") return 7;
        result = RoundTrip(exec);
        if ((string)result["error_code"] != "plugin_not_staged") return 8;

        // Verify SHA-256 digest checks on plugin_load and plugin_exec for same plugin_id@plugin_ver.
        byte[] second = File.ReadAllBytes(args[2]);
        byte[] firstSha = SHA256.Create().ComputeHash(first);
        byte[] secondSha = SHA256.Create().ComputeHash(second);
        var digestLoad = new Dictionary<string, object>
        {
            { "op", "plugin_load" }, { "plugin_id", "kv.digest" }, { "plugin_ver", "1.0.0" },
            { "payload", first }, { "sha256", firstSha }
        };
        result = RoundTrip(digestLoad);
        if ((string)result["status"] != "ok" || Convert.ToBoolean(result["already_loaded"])) return 18;
        result = RoundTrip(digestLoad);
        if ((string)result["status"] != "ok" || !Convert.ToBoolean(result["already_loaded"])) return 19;
        var digestExec = new Dictionary<string, object>
        {
            { "op", "plugin_exec" }, { "plugin_id", "kv.digest" }, { "plugin_ver", "1.0.0" },
            { "sha256", secondSha }, { "args", new Dictionary<string, object> { { "msg", "mismatch" } } }
        };
        result = RoundTrip(digestExec);
        if ((string)result["status"] != "error" || (string)result["error_code"] != "plugin_version_mismatch") return 20;
        digestExec["payload"] = second;
        digestExec["cache"] = true;
        result = RoundTrip(digestExec);
        if ((string)result["status"] != "ok" || (string)((Dictionary<string, object>)result["data"])["ver"] != "2.0") return 21;
        Console.WriteLine("Verified real Assembly.Load plugin staging, nested NTLV execution, LRU access/capacity eviction, version/digest update and unload");
        return 0;
    }

    private static List<string> PluginList()
    {
        var response = RoundTrip(new Dictionary<string, object> { { "op", "plugin_list" } });
        var keys = new List<string>();
        foreach (object key in (List<object>)response["plugins"]) keys.Add((string)key);
        if (Convert.ToInt32(response["cache_count"]) != keys.Count)
            throw new InvalidOperationException("plugin_list cache_count mismatch: " + response["cache_count"] + " vs " + keys.Count);
        if (Convert.ToInt32(response["cache_cap"]) != 16 || Convert.ToInt32(response["cache_max_bytes"]) != 2097152 || Convert.ToInt32(response["max_payload_bytes"]) != 262144)
            throw new InvalidOperationException("plugin_list limits mismatch");
        var details = (List<object>)response["plugin_details"];
        if (details.Count != keys.Count)
            throw new InvalidOperationException("plugin_list plugin_details count mismatch");
        long sumSize = 0;
        foreach (object raw in details)
        {
            var entry = (Dictionary<string, object>)raw;
            int size = Convert.ToInt32(entry["size"]);
            string sha = (string)entry["sha256"];
            if (string.IsNullOrEmpty((string)entry["plugin_id"]) || string.IsNullOrEmpty((string)entry["plugin_ver"]) || size <= 0 || sha == null || sha.Length != 64 || Convert.ToInt64(entry["hits"]) < 0)
                throw new InvalidOperationException("plugin_list detail entry malformed");
            sumSize += size;
        }
        if (Convert.ToInt64(response["cache_bytes"]) != sumSize)
            throw new InvalidOperationException("plugin_list cache_bytes mismatch: " + response["cache_bytes"] + " vs " + sumSize);
        return keys;
    }

    private static byte[] Decrypt(byte[] wire)
    {
        byte[] key = (byte[])connectorType.GetField("_e2cEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] nonce = new byte[12];
        Buffer.BlockCopy(wire, 20, nonce, 0, 12);
        byte[] encrypted = new byte[wire.Length - 72];
        Buffer.BlockCopy(wire, 56, encrypted, 0, encrypted.Length);
        return (byte[])connectorType.GetMethod("ChaCha20Xor").Invoke(null, new object[] { key, (uint)1, nonce, encrypted });
    }
}
