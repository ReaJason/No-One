using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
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
        byte[] wire = TestWire.Pack(connector, mode, plain);
        byte[][] holder = new byte[1][];
        if (!connector.Equals(new object[] { "frame", wire, holder, now }) || holder[0] == null) throw new InvalidOperationException("frame rejected");
        byte[] decrypted = TestWire.Unpack(connector, holder[0], mode);
        return (Dictionary<string, object>)decode.Invoke(null, new object[] { decrypted });
    }

    private static Dictionary<string, object> Call(string method, Dictionary<string, object> args)
    {
        return CallRequest(new Dictionary<string, object> { { "op", "api.call" }, { "method", method }, { "args", args } }, 0);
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
    }

    public static int Main(string[] args)
    {
        string root = Path.Combine(Path.GetTempPath(), "noone-dotnet-api-" + Guid.NewGuid().ToString("N"));
        string outside = root + "-outside";
        Directory.CreateDirectory(root);
        Directory.CreateDirectory(outside);
        try
        {
            string file = Path.Combine(root, "access.log");
            File.WriteAllText(file, "0123456789abcdef");
            string outsideFile = Path.Combine(outside, "access.log");
            File.WriteAllText(outsideFile, "outside");
            connector = Activator.CreateInstance(Assembly.Load(File.ReadAllBytes(args[0])).GetType("NoOneConnector", true), new object[] { new byte[32] });
            encode = connector.GetType().GetMethod("EncodeMap");
            decode = connector.GetType().GetMethod("DecodeMap");
            now = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
            VerifyCodec();

            Require(connector.Equals(new object[] { "_is_allowed_file", file, root }), "allowed path");
            Require(!connector.Equals(new object[] { "_is_allowed_file", outsideFile, root }), "outside path rejected");
            string linkedFile = Path.Combine(root, "linked.log");
            File.CreateSymbolicLink(linkedFile, outsideFile);
            Require(!connector.Equals(new object[] { "_is_allowed_file", linkedFile, root }), "file symlink boundary");
            string linkedDirectory = Path.Combine(root, "linked");
            Directory.CreateSymbolicLink(linkedDirectory, outside);
            Require(!connector.Equals(new object[] { "_is_allowed_file", Path.Combine(linkedDirectory, "access.log"), root }), "directory symlink boundary");

            Environment.SetEnvironmentVariable("APP_ENV", "lab-isolated");
            var result = Call("sys.env_probe", new Dictionary<string, object>());
            Require((string)result["status"] == "ok" && !result.ContainsKey("runtime"), "environment probe data envelope");
            var environment = (Dictionary<string, object>)result["data"];
            var environmentVariables = (Dictionary<string, object>)environment["env"];
            Require(environment["runtime"] is Dictionary<string, object> && Convert.ToInt64(environment["memory_bytes"]) > 0, "environment probe runtime and memory");
            Require((string)environmentVariables["APP_ENV"] == "lab-isolated", "environment probe variable map");

            var removed = Call("fs.stat_read", new Dictionary<string, object> { { "path", file } });
            Require((string)removed["status"] == "error" && (string)removed["error_code"] == "invalid_method", "microkernel removed redundant fs.stat_read");

            result = CallRequest(new Dictionary<string, object> { { "ver", 3 } }, 1);
            Require((string)result["status"] == "ok", "valid NNEP/3.0 handshake version");
            var runtime = (Dictionary<string, object>)result["runtime"];
            var capabilities = (Dictionary<string, object>)result["capabilities"];
            Require((string)runtime["worker_model"] == "resident" && !(bool)runtime["reactive"], "default runtime flags");
            Require(!(bool)capabilities["websocket_upgrade"] && !(bool)capabilities["chunked_streaming"], "default connector capabilities");

            connector = Activator.CreateInstance(connector.GetType(), new object[] { new byte[32], null, 7 | 0x0200, new object() });
            result = CallRequest(new Dictionary<string, object> { { "ver", 3 } }, 1);
            capabilities = (Dictionary<string, object>)result["capabilities"];
            Require((bool)capabilities["websocket_upgrade"] && (bool)capabilities["http2_trailers"] && (bool)capabilities["chunked_streaming"] && (string)capabilities["host_track"] == "dotnet_aspnetcore", "configured host capabilities");

            foreach (var host in new[] { new { Flags = 8, Track = "dotnet_webforms" }, new { Flags = 16, Track = "dotnet_asmx" } })
            {
                connector = Activator.CreateInstance(connector.GetType(), new object[] { new byte[32], null, host.Flags, null });
                result = CallRequest(new Dictionary<string, object> { { "ver", 3 } }, 1);
                capabilities = (Dictionary<string, object>)result["capabilities"];
                Require(!(bool)capabilities["websocket_upgrade"] && !(bool)capabilities["chunked_streaming"] && (string)capabilities["host_track"] == host.Track, host.Track + " capabilities");
            }
            result = CallRequest(new Dictionary<string, object> { { "ver", 2 } }, 1);
            Require((string)result["status"] == "error" && (string)result["error_code"] == "unsupported_version", "NNEP/2.0 handshake version rejected");
            Console.WriteLine("Verified NNEP/3.0 microkernel APIs, path boundaries, handshake and host capabilities");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
        finally { Directory.Delete(root, true); if (Directory.Exists(outside)) Directory.Delete(outside, true); }
    }
}
