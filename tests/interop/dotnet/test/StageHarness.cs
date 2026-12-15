using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;

public static class StageHarness
{
    private static MethodInfo _encode;
    private static MethodInfo _decode;
    private static object _connector;
    private static int _now;

    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static Dictionary<string, object> Call(Dictionary<string, object> request)
    {
        byte[] wire = TestWire.Pack(_connector, request.ContainsKey("ver") ? 1 : 0, (byte[])_encode.Invoke(null, new object[] { request }), 0, 0);
        byte[][] holder = new byte[1][];
        Require(_connector.Equals(new object[] { "frame", wire, holder, _now }) && holder[0] != null, "unary frame rejected");
        return (Dictionary<string, object>)_decode.Invoke(null, new object[] { TestWire.Unpack(_connector, holder[0], request.ContainsKey("ver") ? 1 : 0, 0, 0) });
    }

    private static Dictionary<string, object> Handshake()
    {
        return Call(new Dictionary<string, object> { { "ver", 2 } });
    }

    private static bool Staged(Dictionary<string, object> response)
    {
        return (bool)((Dictionary<string, object>)response["capabilities"])["stream_staged"];
    }

    private static Dictionary<string, object> Stage(byte[] mux, byte[] digest, byte[] bridge, byte[] bridgeDigest)
    {
        var request = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", mux }, { "mux_sha256", digest } };
        if (bridge != null) request["bridge_payload"] = bridge;
        if (bridgeDigest != null) request["bridge_sha256"] = bridgeDigest;
        return Call(request);
    }

    public static int Main(string[] args)
    {
        byte[] core = File.ReadAllBytes(args[0]);
        byte[] mux = File.ReadAllBytes(args[1]);
        Assembly assembly = Assembly.Load(core);
        Type type = assembly.GetType("NoOneConnector", true);
        _encode = type.GetMethod("EncodeMap");
        _decode = type.GetMethod("DecodeMap");
        _now = (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
        byte[] psk = new byte[32];
        byte[] site = new byte[12];
        for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(i + 1);
        for (int i = 0; i < site.Length; i++) site[i] = (byte)(i + 0x30);
        object host = new HostHook();
        _connector = Activator.CreateInstance(type, new object[] { psk, site, 7, host });
        try
        {
            Dictionary<string, object> initial = Handshake();
            Require(!Staged(initial), "initial stream_staged must be false");
            var capabilities = (Dictionary<string, object>)initial["capabilities"];
            Require((string)capabilities["host_track"] == "dotnet_aspnetcore", "ASP.NET Core host track");
            Require(!((Dictionary<string, object>)initial["runtime"]).ContainsKey("stream_staged") && !((Dictionary<string, object>)initial["runtime"]).ContainsKey("host_track"), "capability fields must not be runtime fields");
            Require(!_connector.Equals(new object[] { "mux_open", "http", new object[1], new Sink() }), "mux must be unavailable before staging");

            using (SHA256 sha = SHA256.Create())
            {
                byte[] goodDigest = sha.ComputeHash(mux);
                Require((string)Stage(mux, new byte[0], null, null)["error_code"] == "digest_mismatch", "missing digest rejected");
                byte[] wrongDigest = (byte[])goodDigest.Clone();
                wrongDigest[0] ^= 1;
                Require((string)Stage(mux, wrongDigest, null, null)["error_code"] == "digest_mismatch", "wrong mux digest rejected");
                Require((string)Stage(new byte[0], goodDigest, null, null)["error_code"] == "digest_mismatch", "empty mux rejected");
                byte[] bridge = new byte[] { 1, 2, 3 };
                Require((string)Stage(mux, goodDigest, bridge, null)["error_code"] == "digest_mismatch", "missing bridge digest rejected");
                Require((string)Stage(mux, goodDigest, bridge, goodDigest)["error_code"] == "digest_mismatch", "wrong bridge digest rejected");
                Require(!Staged(Handshake()), "digest failure rollback");
                Dictionary<string, object> staged = Stage(mux, goodDigest, null, null);
                Require((string)staged["status"] == "ok" && Staged(staged) && Staged(Handshake()), "stage activation");
                Require((string)Stage(new byte[0], new byte[0], null, null)["status"] == "ok", "stage idempotence");
                Require(HostHook.InstallAttempts == 0, "mux-only staging must not install host bridge");
                object[] channel = new object[1];
                Require(_connector.Equals(new object[] { "mux_open", "http", channel, new Sink() }), "mux must work after staging");
                Dictionary<string, object> unstaged = Call(new Dictionary<string, object> { { "op", "transport_unstage" } });
                Require(!Staged(unstaged) && !Staged(Handshake()), "unstage capabilities");
                Require(!_connector.Equals(new object[] { "mux_feed", channel[0], new byte[0], _now }), "active channel must close during unstage");
                Require(!_connector.Equals(new object[] { "mux_open", "http", new object[1], new Sink() }), "mux must close after unstaging");
                Require(HostHook.UninstallAttempts == 1, "host rollback hook after unstage");
                Require(!Staged(Call(new Dictionary<string, object> { { "op", "transport_unstage" } })) && HostHook.UninstallAttempts == 1, "repeated unstage must be idempotent");
                byte[] invalidBridge = new byte[] { 0x4d, 0x5a, 0x00 };
                Dictionary<string, object> failure = Stage(mux, goodDigest, invalidBridge, sha.ComputeHash(invalidBridge));
                Require((string)failure["error_code"] == "stage_failed", "invalid bridge stage failure");
                Require(!Staged(Handshake()) && HostHook.UninstallAttempts == 2, "bridge failure rollback");
            }
            Console.WriteLine("Verified real transport stage digest validation, capability fields, idempotence, rollback and unstage on " + typeof(object).Assembly.ImageRuntimeVersion);
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
    }

    private sealed class Sink
    {
        public override bool Equals(object value) { return true; }
        public override int GetHashCode() { return 0; }
    }

    private sealed class HostHook
    {
        public static int InstallAttempts;
        public static int UninstallAttempts;
        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length == 0) return false;
            if (args[0] as string == "install_bridge") { InstallAttempts++; return false; }
            if (args[0] as string == "uninstall_bridge") { UninstallAttempts++; return true; }
            return false;
        }
        public override int GetHashCode() { return 0; }
    }
}
