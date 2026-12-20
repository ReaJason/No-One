using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;

public static class BuiltinApiHarness
{
    private static object connector;
    private static MethodInfo encode;
    private static MethodInfo decode;
    private static int now;

    private static Dictionary<string, object> CallRequest(Dictionary<string, object> request, int mode)
    {
        byte[] plain = (byte[])encode.Invoke(null, new object[] { request });
        byte[] wire = TestWire.Pack(connector, mode, plain, 0, 0);
        byte[][] holder = new byte[1][];
        if (!connector.Equals(new object[] { "frame", wire, holder, now }) || holder[0] == null) throw new InvalidOperationException("frame rejected");
        byte[] response = holder[0];
        byte[] key = (byte[])connector.GetType().GetField("_e2cEnc", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
        byte[] nonce = new byte[12];
        byte[] encrypted = new byte[response.Length - 72];
        Buffer.BlockCopy(response, 20, nonce, 0, 12);
        Buffer.BlockCopy(response, 56, encrypted, 0, encrypted.Length);
        byte[] decrypted = (byte[])connector.GetType().GetMethod("ChaCha20Xor").Invoke(null, new object[] { key, (uint)1, nonce, encrypted });
        return (Dictionary<string, object>)decode.Invoke(null, new object[] { decrypted });
    }

    private static Dictionary<string, object> Call(string method, Dictionary<string, object> args)
    {
        return CallRequest(new Dictionary<string, object> { { "op", "api.call" }, { "method", method }, { "args", args } }, 0);
    }

    private static Dictionary<string, object> Data(string method, Dictionary<string, object> args)
    {
        Dictionary<string, object> response = Call(method, args);
        if ((string)response["status"] != "ok") throw new InvalidOperationException((string)response["error_code"] + ": " + (string)response["error"]);
        response.Remove("status");
        return response;
    }

    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static object SafeDecode(byte[] bytes)
    {
        try { return decode.Invoke(null, new object[] { bytes }); }
        catch (TargetInvocationException ex) { throw new InvalidOperationException("DecodeMap threw for malformed NTLV", ex.InnerException); }
    }

    private static void VerifyCodec()
    {
        var source = new Dictionary<string, object>
        {
            { "null", null }, { "false", false }, { "true", true },
            { "int32", int.MinValue }, { "int64", long.MaxValue }, { "negative64", long.MinValue },
            { "unicode", "中文 🚀 \u0000" }, { "empty_text", "" },
            { "bytes", new byte[] { 0, 1, 127, 128, 255 } }, { "empty_bytes", new byte[0] },
            { "list", new List<object> { null, 42, "值", new byte[0] } },
            { "map", new Dictionary<string, object> { { "nested", true } } }
        };
        byte[] encoded = (byte[])encode.Invoke(null, new object[] { source });
        var decoded = (Dictionary<string, object>)decode.Invoke(null, new object[] { encoded });
        Require(decoded != null && decoded.Count == source.Count, "NTLV complete map round trip");
        Require(decoded["null"] == null && !(bool)decoded["false"] && (bool)decoded["true"], "NTLV null and bool");
        Require((int)decoded["int32"] == int.MinValue && (long)decoded["int64"] == long.MaxValue && (long)decoded["negative64"] == long.MinValue, "NTLV integer boundaries");
        Require((string)decoded["unicode"] == "中文 🚀 \u0000" && (string)decoded["empty_text"] == "", "NTLV UTF-8 strings");
        Require(((byte[])decoded["empty_bytes"]).Length == 0 && ((byte[])decoded["bytes"])[4] == 255, "NTLV raw bytes");
        Require(((List<object>)decoded["list"]).Count == 4 && ((Dictionary<string, object>)decoded["map"]).ContainsKey("nested"), "NTLV containers");
        for (int length = 0; length < encoded.Length; length++)
        {
            byte[] truncated = new byte[length];
            Buffer.BlockCopy(encoded, 0, truncated, 0, length);
            Require(SafeDecode(truncated) == null, "NTLV truncated input at " + length);
        }
        byte[] trailing = new byte[encoded.Length + 1];
        Buffer.BlockCopy(encoded, 0, trailing, 0, encoded.Length);
        Require(decode.Invoke(null, new object[] { trailing }) == null, "NTLV trailing byte");
        Require(decode.Invoke(null, new object[] { new byte[] { 7, 0, 0, 0, 1, 0, 1, 118, 1, 2 } }) == null, "NTLV invalid bool");
        Require(decode.Invoke(null, new object[] { new byte[] { 7, 0, 0, 0, 1, 0, 1, 118, 5, 255, 255, 255, 255 } }) == null, "NTLV length overflow");

        var deep = new List<byte> { 7, 0, 0, 0, 1, 0, 1, 118 };
        for (int i = 0; i < 16; i++) deep.AddRange(new byte[] { 6, 0, 0, 0, 1 });
        deep.Add(0);
        Require(decode.Invoke(null, new object[] { deep.ToArray() }) == null, "NTLV depth limit");
        deep.RemoveAt(deep.Count - 1);
        deep.RemoveRange(deep.Count - 5, 5);
        deep.Add(0);
        var deepMap = (Dictionary<string, object>)decode.Invoke(null, new object[] { deep.ToArray() });
        Require(deepMap != null && deepMap["v"] is List<object>, "NTLV maximum accepted depth");

        var max = new List<byte> { 7, 0, 0, 0, 1, 0, 1, 118, 6, 0, 0, 63, 253 };
        for (int i = 0; i < 16381; i++) max.Add(0);
        var maxElements = (Dictionary<string, object>)SafeDecode(max.ToArray());
        Require(maxElements != null && ((List<object>)maxElements["v"]).Count == 16381, "NTLV maximum accepted elements");
        var excessive = new List<byte> { 7, 0, 0, 0, 1, 0, 1, 118, 6, 0, 0, 63, 254 };
        for (int i = 0; i < 16381; i++) excessive.Add(0);
        Require(decode.Invoke(null, new object[] { excessive.ToArray() }) == null, "NTLV element limit");
    }

    public static int Main(string[] args)
    {
        string root = Path.Combine(Path.GetTempPath(), "noone-dotnet-api-" + Guid.NewGuid().ToString("N"));
        string outside = root + "-outside";
        Directory.CreateDirectory(root);
        try
        {
            string file = Path.Combine(root, "access.log");
            byte[] bytes = Encoding.UTF8.GetBytes("0123456789abcdef");
            File.WriteAllBytes(file, bytes);
            connector = Activator.CreateInstance(Assembly.Load(File.ReadAllBytes(args[0])).GetType("NoOneConnector", true), new object[] { new byte[32] });
            encode = connector.GetType().GetMethod("EncodeMap");
            decode = connector.GetType().GetMethod("DecodeMap");
            now = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
            VerifyCodec();
            Dictionary<string, object> result = Data("fs.stat_read", new Dictionary<string, object> { { "path", file }, { "allowed_roots", root }, { "offset", 2L }, { "length", 4 }, { "hash", true } });
            Require(Convert.ToInt64(result["size"]) == bytes.Length, "file size");
            Require(Convert.ToInt64(result["next_offset"]) == 6, "next offset");
            Require(result["eof"] is bool && !(bool)result["eof"], "file eof");
            Require(result["content"] is byte[] && ((byte[])result["content"]).Length == 4, "file range");
            string expectedSha256;
            string expectedMd5;
            using (SHA256 sha = SHA256.Create()) expectedSha256 = BitConverter.ToString(sha.ComputeHash(bytes)).Replace("-", "").ToLowerInvariant();
            using (MD5 md5 = MD5.Create()) expectedMd5 = BitConverter.ToString(md5.ComputeHash(bytes)).Replace("-", "").ToLowerInvariant();
            Require((string)result["sha256"] == expectedSha256, "sha256 content");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "path", file }, { "allowed_roots", root }, { "hash_algorithm", "md5" } });
            Require((string)result["md5"] == expectedMd5, "md5 content");
            result = Call("fs.stat_read", new Dictionary<string, object> { { "path", file }, { "allowed_roots", root }, { "offset", -1 } });
            Require((string)result["status"] == "error" && (string)result["error_code"] == "invalid_argument", "negative file offset");
            result = Data("log.tail", new Dictionary<string, object> { { "path", file }, { "allowed_roots", root }, { "offset", 12L } });
            Require((bool)result["eof"] && Convert.ToInt64(result["next_offset"]) == bytes.Length, "log offset");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "path", root }, { "allowed_roots", root }, { "offset", 0 }, { "limit", 1 } });
            Require(result["entries"] is List<object> && ((List<object>)result["entries"]).Count == 1, "directory page");
            var legacyEntry = (Dictionary<string, object>)((List<object>)result["entries"])[0];
            Require(legacyEntry.ContainsKey("name") && legacyEntry.ContainsKey("path") && legacyEntry.ContainsKey("type") && legacyEntry.Count == 3, "legacy directory entry contract");
            Require(Convert.ToInt64(result["total"]) == 1 && Convert.ToInt64(result["next_offset"]) == 1, "directory page metadata");
            File.WriteAllText(Path.Combine(root, "next.log"), "next");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "path", root }, { "allowed_roots", root }, { "offset", 1 }, { "limit", 1 } });
            Require((string)((Dictionary<string, object>)((List<object>)result["entries"])[0])["name"] == "next.log", "directory second page");
            Require(Convert.ToInt64(result["total"]) == 2 && Convert.ToInt64(result["next_offset"]) == 2, "directory last page metadata");
            result = Call("fs.stat_read", new Dictionary<string, object> { { "path", root }, { "allowed_roots", root }, { "offset", -1 } });
            Require((string)result["status"] == "error" && (string)result["error_code"] == "invalid_argument", "negative directory offset");
            outside = root + "-outside";
            Directory.CreateDirectory(outside);
            string outsideFile = Path.Combine(outside, "access.log");
            File.WriteAllText(outsideFile, "outside");
            result = Call("fs.stat_read", new Dictionary<string, object> { { "path", outsideFile }, { "allowed_roots", root } });
            Require((string)result["status"] == "error" && (string)result["error_code"] == "permission_denied", "path boundary: " + (result.ContainsKey("error_code") ? result["error_code"] : "unexpected success"));
            string linkedFile = Path.Combine(root, "linked.log");
            File.CreateSymbolicLink(linkedFile, outsideFile);
            result = Call("fs.stat_read", new Dictionary<string, object> { { "path", linkedFile }, { "allowed_roots", root } });
            Require((string)result["status"] == "error" && (string)result["error_code"] == "permission_denied", "file symlink boundary");
            string linkedDirectory = Path.Combine(root, "linked");
            Directory.CreateSymbolicLink(linkedDirectory, outside);
            result = Call("fs.stat_read", new Dictionary<string, object> { { "path", Path.Combine(linkedDirectory, "access.log") }, { "allowed_roots", root } });
            Require((string)result["status"] == "error" && (string)result["error_code"] == "permission_denied", "directory symlink boundary");
            Environment.SetEnvironmentVariable("APP_ENV", "lab-isolated");
            result = Call("sys.env_probe", new Dictionary<string, object>());
            Require((string)result["status"] == "ok" && !result.ContainsKey("runtime"), "environment probe data envelope");
            var environment = (Dictionary<string, object>)result["data"];
            var environmentVariables = (Dictionary<string, object>)environment["env"];
            var environmentAlias = (Dictionary<string, object>)environment["environment"];
            Require(environment["runtime"] is Dictionary<string, object> && Convert.ToInt64(environment["memory_bytes"]) > 0, "environment probe runtime and memory");
            Require((string)environmentVariables["APP_ENV"] == "lab-isolated" && (string)environmentAlias["APP_ENV"] == "lab-isolated", "environment probe variable map");
            var mounts = (List<object>)environment["mounts"];
            Require(mounts.Count > 0 && ((Dictionary<string, object>)mounts[0]).ContainsKey("path"), "environment probe mounts");
            Require(environment.ContainsKey("disk_total_bytes") && environment.ContainsKey("disk_free_bytes") && environment["temp_dir"] is string, "environment probe filesystem metrics");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "action", "stat" }, { "path", file }, { "allowed_roots", root } });
            Require(result.ContainsKey("file_size") && result.ContainsKey("type") && result["type"] is string && !result.ContainsKey("content"), "fs.stat_read stat contract");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "action", "list" }, { "path", root }, { "allowed_roots", root }, { "page", 1 }, { "page_size", 1 } });
            Require(result.ContainsKey("resolved_path") && result.ContainsKey("has_more") && result.ContainsKey("page_size"), "fs.stat_read list contract");
            result = Data("fs.stat_read", new Dictionary<string, object> { { "action", "list" }, { "page", 1 }, { "page_size", 5 } });
            Require(string.Equals((string)result["resolved_path"], Path.GetFullPath(Environment.CurrentDirectory), StringComparison.Ordinal), "fs.stat_read default list cwd contract");
            result = Data("log.tail", new Dictionary<string, object> { { "path", file }, { "allowed_roots", root }, { "offset", 12L }, { "limit", 4 } });
            Require(result.ContainsKey("file_size") && result.ContainsKey("offset") && result["content"] is byte[], "log.tail range contract");
            result = CallRequest(new Dictionary<string, object> { { "ver", 2 } }, 1);
            Require((string)result["status"] == "ok", "valid handshake version");
            var runtime = (Dictionary<string, object>)result["runtime"];
            var capabilities = (Dictionary<string, object>)result["capabilities"];
            Require((string)runtime["worker_model"] == "resident" && !(bool)runtime["reactive"], "default runtime flags");
            Require(!(bool)capabilities["websocket_upgrade"] && !(bool)capabilities["chunked_streaming"], "default connector capabilities: websocket=" + capabilities["websocket_upgrade"] + " chunked=" + capabilities["chunked_streaming"]);
            connector = Activator.CreateInstance(connector.GetType(), new object[] { new byte[32], null, 7, new object() });
            result = CallRequest(new Dictionary<string, object> { { "ver", 2 } }, 1);
            capabilities = (Dictionary<string, object>)result["capabilities"];
            Require((bool)capabilities["websocket_upgrade"] && (bool)capabilities["http2_trailers"] && (bool)capabilities["chunked_streaming"] && (string)capabilities["host_track"] == "dotnet_aspnetcore" && !runtime.ContainsKey("stream_staged") && !runtime.ContainsKey("host_track"), "configured host capabilities");
            foreach (var host in new[] { new { Flags = 8, Track = "dotnet_webforms" }, new { Flags = 16, Track = "dotnet_asmx" } })
            {
                connector = Activator.CreateInstance(connector.GetType(), new object[] { new byte[32], null, host.Flags, null });
                result = CallRequest(new Dictionary<string, object> { { "ver", 2 } }, 1);
                runtime = (Dictionary<string, object>)result["runtime"];
                capabilities = (Dictionary<string, object>)result["capabilities"];
                Require(!(bool)runtime["reactive"], host.Track + " reactive capability");
                Require(!(bool)capabilities["websocket_upgrade"] && !(bool)capabilities["http2_trailers"] && !(bool)capabilities["chunked_streaming"] && !(bool)capabilities["stream_staged"], host.Track + " stream capabilities");
                Require((string)capabilities["host_track"] == host.Track, host.Track + " host track");
                result = CallRequest(new Dictionary<string, object> { { "op", "transport_stage" } }, 0);
                Require((string)result["status"] == "error" && (string)result["error_code"] == "capability_unsupported", host.Track + " transport staging");
            }
            result = CallRequest(new Dictionary<string, object> { { "ver", 1 } }, 1);
            Require((string)result["status"] == "error" && (string)result["error_code"] == "unsupported_version", "handshake version validation");
            Console.WriteLine("Verified declarative filesystem, log offset, path boundary, environment APIs, handshake and host capabilities");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
        finally { Directory.Delete(root, true); if (Directory.Exists(outside)) Directory.Delete(outside, true); }
    }
}
