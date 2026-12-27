using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;

public static class DotNetCodeExecHarness
{
    private sealed class ConnectorSession
    {
        public string Label;
        public object Connector;
        public MethodInfo HandleFrame;
        public MethodInfo EncodeMap;
        public MethodInfo DecodeMap;
        public bool IsNet8;
    }

    public static int Main(string[] args)
    {
        if (args.Length == 0)
        {
            Console.Error.WriteLine("Usage: DotNetCodeExecHarness <args...>");
            return 2;
        }

#if MONO_HARNESS
        if (args.Length < 5)
        {
            Console.Error.WriteLine("Usage (Mono): DotNetCodeExecHarness.exe <NoOneConnector.dll> <DotNetAssemblyPlugin.dll> <DotNetSnippetPlugin.dll> <DotNetInteropPlugin.dll> <DotNetBundlePlugin.dll>");
            return 2;
        }
        return RunMonoSuite(args[0], args[1], args[2], args[3], args[4]);
#else
        if (args.Length < 10)
        {
            Console.Error.WriteLine("Usage: DotNetCodeExecHarness <NoOneConnector.dll> <NoOneConnector_net8.dll> <Asm35.dll> <Asm8.dll> <Snip35.dll> <Snip8.dll> <Interop35.dll> <Interop8.dll> <Bundle35.dll> <Bundle8.dll>");
            return 2;
        }
        return RunDotNetSuite(args);
#endif
    }

#if !MONO_HARNESS
    private static int RunDotNetSuite(string[] args)
    {
        string conn35Path = args[0];
        string conn8Path = args[1];
        string asm35Path = args[2];
        string asm8Path = args[3];
        string snip35Path = args[4];
        string snip8Path = args[5];
        string interop35Path = args[6];
        string interop8Path = args[7];
        string bundle35Path = args[8];
        string bundle8Path = args[9];

        string workDir = Path.Combine(Path.GetTempPath(), "noone-dotnet-codeexec-interop-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(workDir);
        try
        {
            byte[] depNet8 = BuildDotNetAssembly(workDir, "CodeExecDep", false, null,
@"using System;
namespace CodeExecDep {
    public static class Helper {
        public static string Greet(string name) { return ""DepHello:"" + name; }
    }
}");
            byte[] appNet8 = BuildDotNetAssembly(workDir, "CodeExecApp", true,
                new Dictionary<string, byte[]> { { "CodeExecDep.dll", depNet8 } },
@"using System;
using System.Threading.Tasks;
using CodeExecDep;
namespace CodeExecApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine(""ping-out:"" + who);
            return Helper.Greet(who);
        }
        public static async Task<int> Main(string[] args) {
            await Task.Delay(5);
            Console.WriteLine(""async-main:"" + (args != null && args.Length > 0 ? args[0] : ""empty""));
            return 7;
        }
    }
}");
            byte[] largePad = new byte[560 * 1024];
            for (int i = 0; i < largePad.Length; i++) largePad[i] = (byte)(i & 0x7f);
            string largeResPath = Path.Combine(workDir, "large_pad.bin");
            File.WriteAllBytes(largeResPath, largePad);
            byte[] largeAsmNet8 = BuildDotNetAssemblyWithResource(workDir, "CodeExecLarge", largeResPath,
@"using System;
namespace CodeExecLarge {
    public class BigWorker {
        public static string Echo(string msg) { return ""big:"" + msg; }
    }
}");
            byte[] standaloneNet8 = BuildDotNetAssembly(workDir, "CodeExecStandalone", false, null,
@"using System;
namespace CodeExecStandalone {
    public class Greeter {
        public string Say(string s) { return ""standalone:"" + s; }
    }
}");
            byte[] depNetStandard = BuildTargetAssembly(workDir, "CodeExecPkgDep", "netstandard2.0", false, null,
@"using System;
namespace CodeExecDep {
    public static class PkgHelper {
        public static string Tag() { return ""ns20-dep""; }
    }
}");

            byte[] zipBundleNet8 = BuildStoredZip(new List<ZipEntryInput>
            {
                new ZipEntryInput("CodeExecDep.dll", depNet8),
                new ZipEntryInput("CodeExecApp.dll", appNet8),
                new ZipEntryInput("assets/readme.txt", Encoding.UTF8.GetBytes("bundle-resource-text"))
            });
            byte[] nupkgBytes = BuildStoredZip(new List<ZipEntryInput>
            {
                new ZipEntryInput("CodeExecPkg.nuspec", Encoding.UTF8.GetBytes("<package><metadata><id>CodeExecPkg</id><version>1.0.0</version></metadata></package>")),
                new ZipEntryInput("lib/net8.0/CodeExecDep.dll", depNet8),
                new ZipEntryInput("lib/net8.0/CodeExecApp.dll", appNet8),
                new ZipEntryInput("lib/net45/CodeExecDep.dll", depNetStandard),
                new ZipEntryInput("lib/netstandard2.0/CodeExecDep.dll", depNetStandard),
                new ZipEntryInput("runtimes/linux-x64/native/ignored.so", new byte[] { 1, 2, 3, 4 })
            });

            // 1. Verify net35-universal plugins via NoOneConnector.dll
            ConnectorSession sess35 = CreateConnectorSession(conn35Path, false, "net35");
            VerifyConnectorBlobQuotasAndConcurrency(sess35);
            VerifyAssemblyPlugin(sess35, asm35Path, standaloneNet8, null, null, null, false);
            VerifySnippetPluginNet8Host(sess35, snip35Path, false, null, workDir, null);
            VerifyInteropPlugin(sess35, interop35Path, workDir, false);
            VerifyBundlePlugin(sess35, bundle35Path, asm35Path, zipBundleNet8, nupkgBytes, appNet8, workDir, false);

            // 2. Verify net8-universal plugins via NoOneConnector_net8.dll
            ConnectorSession sess8 = CreateConnectorSession(conn8Path, true, "net8");
            VerifyConnectorBlobQuotasAndConcurrency(sess8);
            VerifyAssemblyPlugin(sess8, asm8Path, standaloneNet8, largeAsmNet8, appNet8, depNet8, true);
            string roslynPack = ResolveRoslynPackPath();
            VerifySnippetPluginNet8Host(sess8, snip8Path, true, roslynPack, workDir, standaloneNet8);
            VerifyInteropPlugin(sess8, interop8Path, workDir, true);
            VerifyBundlePlugin(sess8, bundle8Path, asm8Path, zipBundleNet8, nupkgBytes, appNet8, workDir, true);

            Console.WriteLine("Verified dotnet.assembly, dotnet.snippet, dotnet.interop, and dotnet.bundle (net35-universal & net8-universal)");
            return 0;
        }
        finally
        {
            try { if (Directory.Exists(workDir)) Directory.Delete(workDir, true); } catch { }
        }
    }
#endif

#if MONO_HARNESS
    private static int RunMonoSuite(string connPath, string asmPath, string snipPath, string interopPath, string bundlePath)
    {
        string workDir = Path.Combine(Path.GetTempPath(), "noone-mono-codeexec-interop-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(workDir);
        try
        {
            byte[] depBytes = CompileWithMcs(workDir, "MonoExecDep", null, null,
@"using System;
namespace MonoExecDep {
    public static class Helper {
        public static string Greet(string name) { return ""MonoDep:"" + name; }
    }
}");
            byte[] appBytes = CompileWithMcs(workDir, "MonoExecApp", new string[] { Path.Combine(workDir, "MonoExecDep.dll") }, null,
@"using System;
using System.Threading.Tasks;
using MonoExecDep;
namespace MonoExecApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine(""mono-ping:"" + who);
            return Helper.Greet(who);
        }
        public static int Main(string[] args) {
            Console.WriteLine(""mono-main:"" + (args != null && args.Length > 0 ? args[0] : ""empty""));
            return 9;
        }
    }
}");
            byte[] largePad = new byte[560 * 1024];
            for (int i = 0; i < largePad.Length; i++) largePad[i] = (byte)(i & 0x7f);
            string largeResPath = Path.Combine(workDir, "mono_pad.bin");
            File.WriteAllBytes(largeResPath, largePad);
            byte[] largeAsm = CompileWithMcs(workDir, "MonoExecLarge", null, largeResPath,
@"using System;
namespace MonoExecLarge {
    public class BigWorker {
        public static string Echo(string msg) { return ""big:"" + msg; }
    }
}");

            byte[] zipBundle = BuildStoredZip(new List<ZipEntryInput>
            {
                new ZipEntryInput("MonoExecDep.dll", depBytes),
                new ZipEntryInput("MonoExecApp.dll", appBytes),
                new ZipEntryInput("assets/readme.txt", Encoding.UTF8.GetBytes("mono-bundle-resource"))
            });
            byte[] nupkgBytes = BuildStoredZip(new List<ZipEntryInput>
            {
                new ZipEntryInput("MonoExecPkg.nuspec", Encoding.UTF8.GetBytes("<package><metadata><id>MonoExecPkg</id><version>1.0.0</version></metadata></package>")),
                new ZipEntryInput("lib/net45/MonoExecDep.dll", depBytes),
                new ZipEntryInput("lib/net45/MonoExecApp.dll", appBytes),
                new ZipEntryInput("lib/net8.0/MonoExecDep.dll", depBytes)
            });

            ConnectorSession sess = CreateConnectorSession(connPath, false, "mono");
            VerifyConnectorBlobQuotasAndConcurrency(sess);
            VerifyAssemblyPluginMono(sess, asmPath, appBytes, largeAsm);
            VerifySnippetPluginMonoCodeDom(sess, snipPath);
            VerifyInteropPlugin(sess, interopPath, workDir, false);
            VerifyBundlePluginMono(sess, bundlePath, zipBundle, nupkgBytes, workDir);

            Console.WriteLine("Verified net35-universal dotnet.assembly, dotnet.snippet (CodeDom), dotnet.interop, and dotnet.bundle on Mono");
            return 0;
        }
        finally
        {
            try { if (Directory.Exists(workDir)) Directory.Delete(workDir, true); } catch { }
        }
    }
#endif

    private static ConnectorSession CreateConnectorSession(string connectorPath, bool isNet8, string label)
    {
        Assembly asm = Assembly.Load(File.ReadAllBytes(connectorPath));
        Type connType = asm.GetType("NoOneConnector", true);
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(i + 1);
        object conn = Activator.CreateInstance(connType, new object[] { psk });
        return new ConnectorSession
        {
            Label = label,
            Connector = conn,
            HandleFrame = connType.GetMethod("HandleInboundFrame"),
            EncodeMap = connType.GetMethod("EncodeMap"),
            DecodeMap = connType.GetMethod("DecodeMap"),
            IsNet8 = isNet8
        };
    }

    private static Dictionary<string, object> RoundTrip(ConnectorSession sess, Dictionary<string, object> req)
    {
        byte[] plain = (byte[])sess.EncodeMap.Invoke(null, new object[] { req });
#if MONO_HARNESS
        byte[][] outHolder = new byte[1][];
        bool[] errHolder = new bool[1];
        Require(sess.Connector.Equals(new object[] { "_dispatch_rpc", plain, outHolder, errHolder }), sess.Label + " _dispatch_rpc failed");
        return (Dictionary<string, object>)sess.DecodeMap.Invoke(null, new object[] { outHolder[0] });
#else
        byte[] wire = TestWire.Pack(sess.Connector, 0, plain);
        byte[] respWire = (byte[])sess.HandleFrame.Invoke(sess.Connector, new object[] { wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        Require(respWire != null, sess.Label + " HandleInboundFrame returned null");
        byte[] respPlain = TestWire.Unpack(sess.Connector, respWire, 0);
        return (Dictionary<string, object>)sess.DecodeMap.Invoke(null, new object[] { respPlain });
#endif
    }

    private sealed class ConcurrentBlobWorker
    {
        public ConnectorSession Sess;
        public int Index;
        public string Error;
        public ManualResetEvent Done;

        public void Run()
        {
            try
            {
                for (int iter = 0; iter < 3; iter++)
                {
                    byte[] data = new byte[1024 + Index * 37];
                    for (int i = 0; i < data.Length; i++) data[i] = (byte)((i + Index + iter) & 0xff);
                    string hexSha = HexEncode(ComputeSha256(data));
                    var beginResp = RoundTrip(Sess, new Dictionary<string, object>
                    {
                        { "op", "blob_begin" },
                        { "total_size", data.Length },
                        { "sha256", hexSha }
                    });
                    if (!Equals(beginResp["status"], "ok"))
                    {
                        Error = "blob_begin failed: " + GetStr(beginResp, "error_code") + " " + GetStr(beginResp, "error_detail");
                        return;
                    }
                    string blobId = (string)beginResp["blob_id"];
                    int half = data.Length / 2;
                    byte[] c1 = new byte[half];
                    byte[] c2 = new byte[data.Length - half];
                    Buffer.BlockCopy(data, 0, c1, 0, c1.Length);
                    Buffer.BlockCopy(data, half, c2, 0, c2.Length);
                    var a1 = RoundTrip(Sess, new Dictionary<string, object> { { "op", "blob_append" }, { "blob_id", blobId }, { "offset", 0 }, { "chunk", c1 } });
                    if (!Equals(a1["status"], "ok"))
                    {
                        Error = "blob_append 1 failed: " + GetStr(a1, "error_code");
                        return;
                    }
                    if ((iter & 1) == 0)
                    {
                        var ab = RoundTrip(Sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", blobId } });
                        if (!Equals(ab["status"], "ok") || !Convert.ToBoolean(ab["aborted"]))
                        {
                            Error = "blob_abort failed";
                            return;
                        }
                    }
                    else
                    {
                        var a2 = RoundTrip(Sess, new Dictionary<string, object> { { "op", "blob_append" }, { "blob_id", blobId }, { "offset", half }, { "chunk", c2 } });
                        if (!Equals(a2["status"], "ok") || !Convert.ToBoolean(a2["ready"]))
                        {
                            Error = "blob_append 2 failed: " + GetStr(a2, "error_code");
                            return;
                        }
                        var ab = RoundTrip(Sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", blobId } });
                        if (!Equals(ab["status"], "ok") || !Convert.ToBoolean(ab["aborted"]))
                        {
                            Error = "blob_abort ready failed";
                            return;
                        }
                    }
                }
            }
            catch (Exception ex)
            {
                Error = ex.ToString();
            }
            finally
            {
                Done.Set();
            }
        }
    }

    private static void VerifyConnectorBlobQuotasAndConcurrency(ConnectorSession sess)
    {
        // 1. Concurrent blob_stage + blob_abort across 8 threads
        ConcurrentBlobWorker[] workers = new ConcurrentBlobWorker[8];
        for (int i = 0; i < workers.Length; i++)
        {
            workers[i] = new ConcurrentBlobWorker { Sess = sess, Index = i, Done = new ManualResetEvent(false) };
            Thread t = new Thread(workers[i].Run);
            t.IsBackground = true;
            t.Start();
        }
        for (int i = 0; i < workers.Length; i++)
        {
            Require(workers[i].Done.WaitOne(15000, false), sess.Label + " concurrent blob worker timed out");
            workers[i].Done.Close();
            Require(string.IsNullOrEmpty(workers[i].Error), sess.Label + " concurrent blob worker error: " + workers[i].Error);
        }

        // 2. MaxActiveBlobs=8 -> 9th returns too_many_blobs, aborting 1 frees slot
        List<string> stagedIds = new List<string>();
        for (int i = 0; i < 8; i++)
        {
            var b = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 64 } });
            Require(Equals(b["status"], "ok"), sess.Label + " blob_begin slot " + i + " failed: " + GetStr(b, "error_code"));
            stagedIds.Add((string)b["blob_id"]);
        }
        var ninth = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 64 } });
        Require(Equals(ninth["status"], "error") && GetStr(ninth, "error_code") == "too_many_blobs",
            sess.Label + " expected too_many_blobs on 9th active blob, got " + GetStr(ninth, "error_code"));
        RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", stagedIds[0] } });
        var replacement = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 64 } });
        Require(Equals(replacement["status"], "ok"), sess.Label + " blob_begin after abort failed");
        stagedIds[0] = (string)replacement["blob_id"];
        for (int i = 0; i < stagedIds.Count; i++)
        {
            RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", stagedIds[i] } });
        }

        // 3. MaxBlobBytes=32MiB & MaxTotalBlobBytes=64MiB
        var overSingle = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 33554433 } });
        Require(Equals(overSingle["status"], "error") && GetStr(overSingle, "error_code") == "blob_quota_exceeded",
            sess.Label + " expected blob_quota_exceeded for >32MiB single blob");
        var big1 = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 33554432 } });
        var big2 = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 33554432 } });
        Require(Equals(big1["status"], "ok") && Equals(big2["status"], "ok"), sess.Label + " two 32MiB blobs should fit in 64MiB quota");
        var overTotal = RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_begin" }, { "total_size", 1 } });
        Require(Equals(overTotal["status"], "error") && GetStr(overTotal, "error_code") == "blob_quota_exceeded",
            sess.Label + " expected blob_quota_exceeded when 64MiB total quota exhausted");
        RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", (string)big1["blob_id"] } });
        RoundTrip(sess, new Dictionary<string, object> { { "op", "blob_abort" }, { "blob_id", (string)big2["blob_id"] } });
    }

    private static void LoadPlugin(ConnectorSession sess, string pluginId, string pluginPath, bool pinned)
    {
        byte[] payload = File.ReadAllBytes(pluginPath);
        byte[] sha = ComputeSha256(payload);
        var resp = RoundTrip(sess, new Dictionary<string, object>
        {
            { "op", "plugin_load" },
            { "plugin_id", pluginId },
            { "plugin_ver", "1.0.0" },
            { "payload", payload },
            { "sha256", sha },
            { "pinned", pinned }
        });
        Require(Equals(resp["status"], "ok"), sess.Label + " plugin_load " + pluginId + " failed: " + GetStr(resp, "error_detail"));
    }

    private static Dictionary<string, object> ExecPlugin(ConnectorSession sess, string pluginId, Dictionary<string, object> args)
    {
        var resp = RoundTrip(sess, new Dictionary<string, object>
        {
            { "op", "plugin_exec" },
            { "plugin_id", pluginId },
            { "plugin_ver", "1.0.0" },
            { "args", args }
        });
        Require(Equals(resp["status"], "ok"), sess.Label + " plugin_exec " + pluginId + " failed: " + GetStr(resp, "error_code") + " " + GetStr(resp, "error_detail"));
        return (Dictionary<string, object>)resp["data"];
    }

    private static string UploadBlob(ConnectorSession sess, byte[] data)
    {
        byte[] sha = ComputeSha256(data);
        var beginResp = RoundTrip(sess, new Dictionary<string, object>
        {
            { "op", "blob_begin" },
            { "total_size", data.Length },
            { "sha256", sha }
        });
        Require(Equals(beginResp["status"], "ok"), sess.Label + " blob_begin failed: " + GetStr(beginResp, "error_detail"));
        string blobId = (string)beginResp["blob_id"];
        int maxChunk = Convert.ToInt32(beginResp["max_chunk_bytes"]);
        int offset = 0;
        bool ready = false;
        while (offset < data.Length)
        {
            int len = Math.Min(maxChunk, data.Length - offset);
            byte[] chunk = new byte[len];
            Buffer.BlockCopy(data, offset, chunk, 0, len);
            var appResp = RoundTrip(sess, new Dictionary<string, object>
            {
                { "op", "blob_append" },
                { "blob_id", blobId },
                { "offset", offset },
                { "chunk", chunk }
            });
            Require(Equals(appResp["status"], "ok"), sess.Label + " blob_append failed: " + GetStr(appResp, "error_detail"));
            offset += len;
            ready = Convert.ToBoolean(appResp["ready"]);
        }
        Require(ready, sess.Label + " blob_append never marked ready");
        return blobId;
    }

    // ==================== dotnet.assembly ====================

    private static void VerifyAssemblyPlugin(
        ConnectorSession sess,
        string pluginPath,
        byte[] standaloneAsm,
        byte[] largeAsm,
        byte[] appAsm,
        byte[] depAsm,
        bool isNet8Variant)
    {
        LoadPlugin(sess, "dotnet.assembly", pluginPath, false);

        // 1. inspect defaults to ephemeral (cache=false); explicit cache=true caches asm_id for invoke
        var ephemInsp = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
        {
            { "action", "inspect" },
            { "payload", standaloneAsm },
            { "sha256", HexEncode(ComputeSha256(standaloneAsm)) }
        });
        Require(Equals(ephemInsp["ok"], "1") && !ephemInsp.ContainsKey("asm_id"),
            sess.Label + " dotnet.assembly default inspect should be ephemeral (no asm_id)");

        var inspOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
        {
            { "action", "inspect" },
            { "payload", standaloneAsm },
            { "sha256", HexEncode(ComputeSha256(standaloneAsm)) },
            { "cache", true }
        });
        Require(Equals(inspOut["ok"], "1"), sess.Label + " dotnet.assembly inspect failed: " + GetStr(inspOut, "error_message"));
        string asmId = GetStr(inspOut, "asm_id");
        Require(asmId.StartsWith("asm_", StringComparison.Ordinal), sess.Label + " missing asm_id");

        var invOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
        {
            { "action", "invoke" },
            { "asm_id", asmId },
            { "type_name", "CodeExecStandalone.Greeter" },
            { "method", "Say" },
            { "args", new List<object> { "World" } }
        });
        Require(Equals(invOut["ok"], "1") && GetStr(invOut, "result") == "standalone:World", sess.Label + " dotnet.assembly invoke mismatch: " + GetStr(invOut, "result"));

        if (!isNet8Variant)
        {
            // net35-universal rejects bcl_only parent context cleanly
            var bclDenied = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "inspect" },
                { "payload", standaloneAsm },
                { "parent", new Dictionary<string, object> { { "kind", "bcl_only" } } }
            });
            Require(Equals(bclDenied["ok"], "0") && GetStr(bclDenied, "error_code") == "unsupported_parent_context",
                sess.Label + " net35 bcl_only expected unsupported_parent_context, got " + GetStr(bclDenied, "error_code"));
            return;
        }

        // 2. net8 >512 KiB assembly staged via blob_stage + bcl_only parent context
        Require(largeAsm != null && largeAsm.Length > 512 * 1024, sess.Label + " largeAsm must exceed 512 KiB");
        string largeBlobId = UploadBlob(sess, largeAsm);
        var largeInsp = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
        {
            { "action", "inspect" },
            { "blob_id", largeBlobId },
            { "sha256", HexEncode(ComputeSha256(largeAsm)) },
            { "cache", true },
            { "parent", new Dictionary<string, object> { { "kind", "bcl_only" } } }
        });
        Require(Equals(largeInsp["ok"], "1") && GetStr(largeInsp, "parent_kind") == "bcl_only",
            sess.Label + " blob_staged large assembly inspect failed: " + GetStr(largeInsp, "error_message"));
        string largeAsmId = GetStr(largeInsp, "asm_id");

        var largeInv = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
        {
            { "action", "invoke" },
            { "asm_id", largeAsmId },
            { "type_name", "CodeExecLarge.BigWorker" },
            { "method", "Echo" },
            { "args", new List<object> { "blob" } }
        });
        Require(Equals(largeInv["ok"], "1") && GetStr(largeInv, "result") == "big:blob", sess.Label + " large assembly invoke mismatch");

        // 3. run_main with async Task<int> Main(string[]) (providing depAsm next to appAsm? No, test Task<int> Main via CodeExecApp when dep is mounted or standalone async assembly)
        // Build an async Task<int> Main standalone assembly or use bundle parent below; let's verify list_handles & unload first.
        var listOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object> { { "action", "list_handles" } });
        Require(Equals(listOut["ok"], "1") && Convert.ToInt32(listOut["count"]) >= 2, sess.Label + " list_handles count mismatch");

        var unlOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object> { { "action", "unload" }, { "asm_id", largeAsmId } });
        Require(Equals(unlOut["ok"], "1") && Convert.ToBoolean(unlOut["unload_supported"]), sess.Label + " net8 unload failed");
        var unlAll = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object> { { "action", "unload" }, { "asm_id", "*" } });
        Require(Equals(unlAll["ok"], "1"), sess.Label + " net8 unload * failed");
    }

#if MONO_HARNESS
    private static void VerifyAssemblyPluginMono(ConnectorSession sess, string pluginPath, byte[] appAsm, byte[] largeAsm)
    {
        LoadPlugin(sess, "dotnet.assembly", pluginPath, false);
        string workDir = Path.Combine(Path.GetTempPath(), "noone-mono-asm-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(workDir);
        try
        {
            byte[] standalone = CompileWithMcs(workDir, "MonoStandalone", null, null,
@"using System;
namespace MonoStandalone {
    public class Greeter {
        public string Say(string s) { return ""mono:"" + s; }
        public static int Main(string[] args) {
            Console.WriteLine(""mono-entry:"" + (args != null && args.Length > 0 ? args[0] : ""none""));
            return 11;
        }
    }
}");
            var inspOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "inspect" },
                { "payload", standalone },
                { "cache", true }
            });
            Require(Equals(inspOut["ok"], "1"), "mono dotnet.assembly inspect failed: " + GetStr(inspOut, "error_message"));
            string asmId = GetStr(inspOut, "asm_id");

            var invOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "invoke" },
                { "asm_id", asmId },
                { "type_name", "MonoStandalone.Greeter" },
                { "method", "Say" },
                { "args", new List<object> { "Mono" } }
            });
            Require(Equals(invOut["ok"], "1") && GetStr(invOut, "result") == "mono:Mono", "mono invoke mismatch");

            var mainOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "run_main" },
                { "asm_id", asmId },
                { "args", new List<object> { "arg1" } }
            });
            Require(Equals(mainOut["ok"], "1") && Convert.ToInt32(mainOut["exit_code"]) == 11 && GetStr(mainOut, "stdout").IndexOf("mono-entry:arg1", StringComparison.Ordinal) >= 0,
                "mono run_main mismatch");

            string blobId = UploadBlob(sess, largeAsm);
            var blobInsp = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "inspect" },
                { "blob_id", blobId }
            });
            Require(Equals(blobInsp["ok"], "1"), "mono >512 KiB blob_stage inspect failed: " + GetStr(blobInsp, "error_message"));

            var unlOut = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object> { { "action", "unload" }, { "asm_id", asmId } });
            Require(Equals(unlOut["ok"], "1") && !Convert.ToBoolean(unlOut["unload_supported"]) && Convert.ToBoolean(unlOut["resident_until_recycle"]),
                "mono unload expected unload_supported=false resident_until_recycle=true");
        }
        finally
        {
            try { if (Directory.Exists(workDir)) Directory.Delete(workDir, true); } catch { }
        }
    }
#endif

    // ==================== dotnet.snippet ====================

    private static void VerifySnippetPluginNet8Host(ConnectorSession sess, string pluginPath, bool isNet8Variant, string roslynPackPath, string workDir, byte[] standaloneRefBytes)
    {
        LoadPlugin(sess, "dotnet.snippet", pluginPath, false);

        var statusBefore = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object> { { "action", "compiler_status" } });

        if (!isNet8Variant)
        {
            // DotNetSnippetPlugin.dll (net35-universal) targets .NET Framework/Mono CodeDom;
            // on a .NET Core/.NET 8 host without System.CodeDom, it either reports installed=false or snippet_error.
            if (Equals(statusBefore["ok"], "1"))
            {
                Require(GetStr(statusBefore, "backend") == "codedom", sess.Label + " net35 snippet expected backend=codedom");
                if (!Convert.ToBoolean(statusBefore["installed"]))
                {
                    var unavail = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
                    {
                        { "action", "compile" }, { "mode", "body" }, { "source", "return 1;" }
                    });
                    Require(Equals(unavail["ok"], "0") && GetStr(unavail, "error_code") == "compiler_unavailable",
                        sess.Label + " net35 without CodeDom expected compiler_unavailable, got " + GetStr(unavail, "error_code"));
                }
            }
            else
            {
                Require(GetStr(statusBefore, "error_code").Length > 0, sess.Label + " net35 compiler_status error missing error_code");
            }
            return;
        }
        Require(Equals(statusBefore["ok"], "1"), sess.Label + " compiler_status failed: " + GetStr(statusBefore, "error_message"));

        Require(GetStr(statusBefore, "backend") == "roslyn" && !Convert.ToBoolean(statusBefore["installed"]),
            sess.Label + " net8 snippet expected backend=roslyn installed=false initially");

        // Before install: compiler_unavailable
        var preRun = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" }, { "mode", "body" }, { "source", "return 1;" }
        });
        Require(Equals(preRun["ok"], "0") && GetStr(preRun, "error_code") == "compiler_unavailable",
            sess.Label + " net8 before Roslyn install expected compiler_unavailable");

        if (string.IsNullOrEmpty(roslynPackPath) || !File.Exists(roslynPackPath))
        {
            Console.WriteLine("Roslyn pack not present; verified net8 compiler_status + compiler_unavailable");
            return;
        }

        byte[] packBytes = File.ReadAllBytes(roslynPackPath);
        string packBlobId = UploadBlob(sess, packBytes);
        var instOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "compiler_install" },
            { "blob_id", packBlobId },
            { "sha256", HexEncode(ComputeSha256(packBytes)) }
        });
        Require(Equals(instOut["ok"], "1") && Convert.ToBoolean(instOut["installed"]) && Convert.ToInt32(instOut["assembly_count"]) >= 2,
            sess.Label + " Roslyn compiler_install failed: " + GetStr(instOut, "error_message"));

        // Mode = body (compile + run)
        var compileOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "compile" },
            { "mode", "body" },
            { "source", "Println(\"hi:\" + Args[0]);\nreturn Params[\"k\"];" }
        });
        Require(Equals(compileOut["ok"], "1") && compileOut["assembly_bytes"] is byte[], sess.Label + " Roslyn compile body failed");

        var bodyRun = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" },
            { "mode", "body" },
            { "source", "Println(\"body:\" + Args[0]);\nreturn Params[\"token\"];" },
            { "args", new List<object> { "v1" } },
            { "params", new Dictionary<string, object> { { "token", "plain-snip-secret" } } }
        });
        Require(Equals(bodyRun["ok"], "1") && GetStr(bodyRun, "result") == "plain-snip-secret" && GetStr(bodyRun, "output").IndexOf("body:v1", StringComparison.Ordinal) >= 0,
            sess.Label + " Roslyn run body mismatch: " + GetStr(bodyRun, "error_message"));

        // Mode = class (ToString & explicit method)
        var classRun = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" },
            { "mode", "class" },
            { "entry_class", "DemoSnippetClass" },
            { "source",
@"public class DemoSnippetClass {
    public override string ToString() { return ""class-tostring-ok""; }
    public string Compute(string[] args) { return ""computed:"" + (args.Length > 0 ? args[0] : """"); }
}" }
        });
        Require(Equals(classRun["ok"], "1") && GetStr(classRun, "result") == "class-tostring-ok",
            sess.Label + " Roslyn run class ToString mismatch: " + GetStr(classRun, "error_message"));

        // Console.WriteLine + Println + Params + explicit disk DLL reference in allowed_roots (SnippetExecLoadContext)
        if (standaloneRefBytes != null && standaloneRefBytes.Length > 0)
        {
            string allowedRefDir = Path.Combine(workDir, "snip_allowed_refs");
            string outsideRefDir = Path.Combine(workDir, "snip_outside_refs");
            Directory.CreateDirectory(allowedRefDir);
            Directory.CreateDirectory(outsideRefDir);
            string diskRefPath = Path.Combine(allowedRefDir, "CodeExecStandalone.dll");
            string outsideRefPath = Path.Combine(outsideRefDir, "CodeExecStandalone.dll");
            File.WriteAllBytes(diskRefPath, standaloneRefBytes);
            File.WriteAllBytes(outsideRefPath, standaloneRefBytes);

            var diskRefRun = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
            {
                { "action", "run" },
                { "mode", "body" },
                { "capture_console", true },
                { "allowed_roots", allowedRefDir },
                { "references", new List<object> { diskRefPath } },
                { "params", new Dictionary<string, object> { { "who", "RoslynDisk" } } },
                { "source", "Console.WriteLine(\"cw:\" + Params[\"who\"]);\nPrintln(\"pl:\" + Params[\"who\"]);\nreturn new CodeExecStandalone.Greeter().Say(Params[\"who\"]);" }
            });
            Require(Equals(diskRefRun["ok"], "1")
                && GetStr(diskRefRun, "backend") == "roslyn"
                && GetStr(diskRefRun, "assembly_name").Length > 0
                && GetStr(diskRefRun, "stdout").IndexOf("cw:RoslynDisk", StringComparison.Ordinal) >= 0
                && GetStr(diskRefRun, "output").IndexOf("pl:RoslynDisk", StringComparison.Ordinal) >= 0
                && GetStr(diskRefRun, "result") == "standalone:RoslynDisk",
                sess.Label + " Roslyn disk ref + Console.WriteLine mismatch: " + GetStr(diskRefRun, "error_message"));

            // C:evil.dll drive-relative syntax rejected
            var driveRefDenied = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
            {
                { "action", "compile" },
                { "mode", "body" },
                { "allowed_roots", allowedRefDir },
                { "references", new List<object> { "C:evil.dll" } },
                { "source", "return 1;" }
            });
            Require(Equals(driveRefDenied["ok"], "0") && GetStr(driveRefDenied, "error_code") == "path_not_allowed",
                sess.Label + " snippet C:evil.dll expected path_not_allowed, got " + GetStr(driveRefDenied, "error_code"));

#if !MONO_HARNESS
            if (Path.DirectorySeparatorChar == '/')
            {
                string symAnc = Path.Combine(allowedRefDir, "sym_escape");
                if (!Directory.Exists(symAnc)) Directory.CreateSymbolicLink(symAnc, outsideRefDir);
                var symEscapeDenied = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
                {
                    { "action", "compile" },
                    { "mode", "body" },
                    { "allowed_roots", allowedRefDir },
                    { "references", new List<object> { Path.Combine(symAnc, "CodeExecStandalone.dll") } },
                    { "source", "return 1;" }
                });
                Require(Equals(symEscapeDenied["ok"], "0") && GetStr(symEscapeDenied, "error_code") == "path_not_allowed",
                    sess.Label + " snippet symlink ancestor escape expected path_not_allowed, got " + GetStr(symEscapeDenied, "error_code"));
            }
#endif
        }

        var uninstOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object> { { "action", "compiler_uninstall" } });
        Require(Equals(uninstOut["ok"], "1") && !Convert.ToBoolean(uninstOut["installed"]), sess.Label + " compiler_uninstall failed");

        var postRun = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" }, { "mode", "body" }, { "source", "return 1;" }
        });
        Require(Equals(postRun["ok"], "0") && GetStr(postRun, "error_code") == "compiler_unavailable",
            sess.Label + " net8 after Roslyn uninstall expected compiler_unavailable");
    }

#if MONO_HARNESS
    private static void VerifySnippetPluginMonoCodeDom(ConnectorSession sess, string pluginPath)
    {
        LoadPlugin(sess, "dotnet.snippet", pluginPath, false);
        var st = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object> { { "action", "compiler_status" } });
        Require(Equals(st["ok"], "1") && GetStr(st, "backend") == "codedom" && Convert.ToBoolean(st["installed"]),
            "mono dotnet.snippet expected backend=codedom installed=true");

        var compOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "compile" },
            { "mode", "body" },
            { "source", "Println(\"mono-codedom\"); return 42;" }
        });
        Require(Equals(compOut["ok"], "1") && compOut["assembly_bytes"] is byte[], "mono CodeDom compile failed: " + GetStr(compOut, "error_message"));

        var bodyOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" },
            { "mode", "body" },
            { "source", "Println(\"mono-arg:\" + Args[0]); return Params[\"p\"];" },
            { "args", new List<object> { "x" } },
            { "params", new Dictionary<string, object> { { "p", "mono-codedom-ok" } } }
        });
        Require(Equals(bodyOut["ok"], "1") && GetStr(bodyOut, "result") == "mono-codedom-ok" && GetStr(bodyOut, "output").IndexOf("mono-arg:x", StringComparison.Ordinal) >= 0,
            "mono CodeDom run body mismatch: " + GetStr(bodyOut, "error_message"));

        var classOut = ExecPlugin(sess, "dotnet.snippet", new Dictionary<string, object>
        {
            { "action", "run" },
            { "mode", "class" },
            { "entry_class", "MonoClassSnip" },
            { "source", "public class MonoClassSnip { public override string ToString() { return \"mono-class-ok\"; } }" }
        });
        Require(Equals(classOut["ok"], "1") && GetStr(classOut, "result") == "mono-class-ok",
            "mono CodeDom run class mismatch: " + GetStr(classOut, "error_message"));
    }
#endif

    // ==================== dotnet.interop ====================

    private static void VerifyInteropPlugin(ConnectorSession sess, string pluginPath, string workDir, bool isNet8Variant)
    {
        LoadPlugin(sess, "dotnet.interop", pluginPath, false);

        string libcName = ResolvePlatformLibc();
        var loadOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "load_library" },
            { "library", libcName }
        });
        Require(Equals(loadOut["ok"], "1"), sess.Label + " load_library(" + libcName + ") failed: " + GetStr(loadOut, "error_message"));
        string libId = GetStr(loadOut, "lib_id");

        // allowed_roots path check
        var deniedOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "load_library" },
            { "library", "/nonexistent-outside/libfoo.so" },
            { "allowed_roots", workDir }
        });
        Require(Equals(deniedOut["ok"], "0") && GetStr(deniedOut, "error_code") == "path_not_allowed",
            sess.Label + " expected path_not_allowed for out-of-roots library path");

        // get_export getpid & strlen
        var pidExp = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "get_export" }, { "lib_id", libId }, { "symbol", Path.DirectorySeparatorChar == '\\' ? "_getpid" : "getpid" }
        });
        Require(Equals(pidExp["ok"], "1") && GetStr(pidExp, "fn_ptr").Length > 0, sess.Label + " get_export getpid failed");

        var strlenExp = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "get_export" }, { "lib_id", libId }, { "symbol", "strlen" }
        });
        Require(Equals(strlenExp["ok"], "1"), sess.Label + " get_export strlen failed");

        // EmitCalli invoke strlen("hello") == 5 with capture_last_error
        var callStrlen = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "call" },
            { "lib_id", libId },
            { "symbol", "strlen" },
            { "return_type", "int32" },
            { "capture_last_error", true },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "cstring" }, { "value", "hello" } } } }
        });
        Require(Equals(callStrlen["ok"], "1") && Convert.ToInt32(callStrlen["result"]) == 5 && callStrlen.ContainsKey("last_error"),
            sess.Label + " EmitCalli strlen('hello') mismatch: " + GetStr(callStrlen, "error_message"));

        // alloc / write_cstring / read_cstring / free
        var allocOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "alloc" }, { "size", 64 }
        });
        Require(Equals(allocOut["ok"], "1"), sess.Label + " alloc failed");
        string memId = GetStr(allocOut, "mem_id");

        var writeOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "write_cstring" }, { "mem_id", memId }, { "value", "interop-mem-plain" }
        });
        Require(Equals(writeOut["ok"], "1"), sess.Label + " write_cstring failed");

        var readOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "read_cstring" }, { "mem_id", memId }, { "length", 32 }
        });
        Require(Equals(readOut["ok"], "1") && GetStr(readOut, "value") == "interop-mem-plain", sess.Label + " read_cstring mismatch");

        var freeOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "free" }, { "mem_id", memId }
        });
        Require(Equals(freeOut["ok"], "1") && Convert.ToBoolean(freeOut["freed"]), sess.Label + " free failed");

        // Verify tools:interop cross-plugin bridge via hostCtx["services"] + handle_in_use + force unload
        FieldInfo svcField = sess.Connector.GetType().GetField("_hostServices", BindingFlags.Instance | BindingFlags.NonPublic);
        Require(svcField != null, sess.Label + " _hostServices field missing on connector");
        var services = (Dictionary<string, object>)svcField.GetValue(sess.Connector);
        object bridge;
        lock (services) { services.TryGetValue("tools:interop", out bridge); }
        Require(bridge != null, sess.Label + " tools:interop not registered in hostCtx.services");

        object[] hasHolder = new object[1];
        Require(bridge.Equals(new object[] { "has", libcName, hasHolder }) && Convert.ToBoolean(hasHolder[0]),
            sess.Label + " tools:interop bridge has() failed");

        var acqOut = new Dictionary<string, object>();
        Require(bridge.Equals(new object[] { "acquire", new Dictionary<string, object> { { "lib_id", libId }, { "consumer_id", "test-consumer" } }, acqOut }),
            sess.Label + " tools:interop bridge acquire() failed");
        string leaseId = GetStr(acqOut, "lease_id");
        Require(leaseId.StartsWith("lease_", StringComparison.Ordinal), sess.Label + " invalid lease_id");

        var brInvOut = new Dictionary<string, object>();
        Require(bridge.Equals(new object[] { "invoke", new Dictionary<string, object>
        {
            { "lease_id", leaseId }, { "symbol", "strlen" }, { "return_type", "int32" },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "cstring" }, { "value", "bridge" } } } }
        }, brInvOut }) && Convert.ToInt32(brInvOut["result"]) == 6,
            sess.Label + " tools:interop bridge invoke() mismatch");

        // C:evil.dll drive-relative syntax path check
        var driveDenied = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "load_library" },
            { "library", "C:evil.dll" },
            { "allowed_roots", workDir }
        });
        Require(Equals(driveDenied["ok"], "0") && GetStr(driveDenied, "error_code") == "path_not_allowed",
            sess.Label + " expected path_not_allowed for C:evil.dll, got " + GetStr(driveDenied, "error_code"));

        // Numeric marshaling: int32 (negative), double (strtod), pointer (null & mem_*), cstring, capture_last_error (ERANGE)
        var callAbs = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "call" },
            { "lib_id", libId },
            { "symbol", "abs" },
            { "return_type", "int32" },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "int32" }, { "value", -123 } } } }
        });
        Require(Equals(callAbs["ok"], "1") && Convert.ToInt32(callAbs["result"]) == 123,
            sess.Label + " EmitCalli abs(-123) mismatch: " + GetStr(callAbs, "error_message"));

        // Verify invoke alias + bool32/winbool 4-byte return type
        var invokeBool32 = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "invoke" },
            { "lib_id", libId },
            { "symbol", "abs" },
            { "return_type", "bool32" },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "int32" }, { "value", -5 } } } }
        });
        Require(Equals(invokeBool32["ok"], "1") && Convert.ToBoolean(invokeBool32["result"]),
            sess.Label + " EmitCalli invoke bool32(-5) expected true: " + GetStr(invokeBool32, "error_message"));

        var invokeWinboolZero = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "invoke" },
            { "lib_id", libId },
            { "symbol", "abs" },
            { "return_type", "winbool" },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "int32" }, { "value", 0 } } } }
        });
        Require(Equals(invokeWinboolZero["ok"], "1") && !Convert.ToBoolean(invokeWinboolZero["result"]),
            sess.Label + " EmitCalli invoke winbool(0) expected false: " + GetStr(invokeWinboolZero, "error_message"));

        var callStrtod = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "call" },
            { "lib_id", libId },
            { "symbol", "strtod" },
            { "return_type", "double" },
            { "args", new List<object>
            {
                new Dictionary<string, object> { { "type", "cstring" }, { "value", "3.25" } },
                new Dictionary<string, object> { { "type", "pointer" }, { "value", null } }
            } }
        });
        Require(Equals(callStrtod["ok"], "1") && Math.Abs(Convert.ToDouble(callStrtod["result"], CultureInfo.InvariantCulture) - 3.25) < 0.0001,
            sess.Label + " EmitCalli strtod('3.25', null) mismatch: " + GetStr(callStrtod, "result") + " " + GetStr(callStrtod, "error_message"));

        var callRangeErr = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "call" },
            { "lib_id", libId },
            { "symbol", "strtol" },
            { "return_type", "int64" },
            { "capture_last_error", true },
            { "args", new List<object>
            {
                new Dictionary<string, object> { { "type", "cstring" }, { "value", "99999999999999999999999999999999" } },
                new Dictionary<string, object> { { "type", "pointer" }, { "value", null } },
                new Dictionary<string, object> { { "type", "int32" }, { "value", 10 } }
            } }
        });
        Require(Equals(callRangeErr["ok"], "1") && Convert.ToInt32(callRangeErr["last_error"]) != 0,
            sess.Label + " EmitCalli strtol overflow expected non-zero errno, got " + GetStr(callRangeErr, "last_error"));

        var allocStr = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "alloc_string" }, { "value", "ptr-len-9" }
        });
        Require(Equals(allocStr["ok"], "1"), sess.Label + " alloc_string failed");
        string strMemId = GetStr(allocStr, "mem_id");
        var callPtrStrlen = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "call" },
            { "lib_id", libId },
            { "symbol", "strlen" },
            { "return_type", "int32" },
            { "args", new List<object> { new Dictionary<string, object> { { "type", "pointer" }, { "value", strMemId } } } }
        });
        Require(Equals(callPtrStrlen["ok"], "1") && Convert.ToInt32(callPtrStrlen["result"]) == 9,
            sess.Label + " EmitCalli strlen(mem_id pointer) mismatch: " + GetStr(callPtrStrlen, "result"));
        ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object> { { "action", "free" }, { "mem_id", strMemId } });

        // Release library without force while lease is active -> handle_in_use
        var inUseOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "release_library" }, { "lib_id", libId }
        });
        Require(Equals(inUseOut["ok"], "0") && GetStr(inUseOut, "error_code") == "handle_in_use",
            sess.Label + " expected handle_in_use when releasing leased library without force");

        // Force release via unload_library alias unloads library and cleans lease
        var forceRel = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "unload_library" }, { "lib_id", libId }, { "force", true }
        });
        Require(Equals(forceRel["ok"], "1") && Convert.ToBoolean(forceRel["released"]),
            sess.Label + " force unload_library failed");

        var missingRel = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object>
        {
            { "action", "release_library" }, { "lib_id", libId }
        });
        Require(Equals(missingRel["ok"], "0") && GetStr(missingRel, "error_code") == "handle_not_found",
            sess.Label + " expected handle_not_found for released lib_id, got " + GetStr(missingRel, "error_code"));

        var lastErrOut = ExecPlugin(sess, "dotnet.interop", new Dictionary<string, object> { { "action", "get_last_error" } });
        Require(Equals(lastErrOut["ok"], "1") && lastErrOut.ContainsKey("last_error"), sess.Label + " get_last_error failed");
    }

    // ==================== dotnet.bundle ====================

    private static void VerifyBundlePlugin(
        ConnectorSession sess,
        string bundlePluginPath,
        string asmPluginPath,
        byte[] zipBundle,
        byte[] nupkgBundle,
        byte[] appAsm,
        string workDir,
        bool isNet8Variant)
    {
        LoadPlugin(sess, "dotnet.bundle", bundlePluginPath, false);

        // 1. Load ZIP bundle (memory)
        var loadZip = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "load" },
            { "mode", "memory" },
            { "bundle_bytes", zipBundle },
            { "label", "interop-zip" }
        });
        Require(Equals(loadZip["ok"], "1"), sess.Label + " bundle load zip failed: " + GetStr(loadZip, "error_message"));
        string zipBndId = GetStr(loadZip, "bundle_id");

        var listAsm = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "list_assemblies" }, { "bundle_id", zipBndId }
        });
        Require(Equals(listAsm["ok"], "1") && ((List<object>)listAsm["assemblies"]).Count == 2,
            sess.Label + " list_assemblies count mismatch");

        var listTypes = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "list_types" }, { "bundle_id", zipBndId }, { "query", "Runner" }
        });
        Require(Equals(listTypes["ok"], "1") && Convert.ToInt32(listTypes["total_types"]) >= 1,
            sess.Label + " list_types mismatch");

        var listRes = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "list_resources" }, { "bundle_id", zipBndId }
        });
        Require(Equals(listRes["ok"], "1") && Convert.ToInt32(listRes["total_resources"]) >= 1,
            sess.Label + " list_resources mismatch");

        var invBundle = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "invoke" },
            { "bundle_id", zipBndId },
            { "assembly_name", "CodeExecApp" },
            { "type_name", "CodeExecApp.Runner" },
            { "method", "Ping" },
            { "args", new List<object> { "Bundle" } }
        });
        Require(Equals(invBundle["ok"], "1") && GetStr(invBundle, "result") == "DepHello:Bundle",
            sess.Label + " bundle invoke mismatch: " + GetStr(invBundle, "error_message"));

        var mainBundle = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "run_main" },
            { "bundle_id", zipBndId },
            { "assembly_name", "CodeExecApp" },
            { "args", new List<object> { "argA" } }
        });
        Require(Equals(mainBundle["ok"], "1") && GetStr(mainBundle, "result") == "7" && GetStr(mainBundle, "stdout").IndexOf("async-main:argA", StringComparison.Ordinal) >= 0,
            sess.Label + " bundle async Main mismatch: " + GetStr(mainBundle, "error_message"));

        // 2. .nupkg TFM selection on disk
        string nupkgPath = Path.Combine(workDir, "CodeExecPkg.1.0.0.nupkg");
        File.WriteAllBytes(nupkgPath, nupkgBundle);
        var loadNupkg = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "load" },
            { "mode", "disk" },
            { "path", nupkgPath },
            { "allowed_roots", workDir }
        });
        Require(Equals(loadNupkg["ok"], "1"), sess.Label + " nupkg load failed: " + GetStr(loadNupkg, "error_message"));
        string nupkgBndId = GetStr(loadNupkg, "bundle_id");
        string wantTfm = isNet8Variant ? "net8.0" : "net45";
        Require(GetStr(loadNupkg, "selected_tfm") == wantTfm,
            sess.Label + " nupkg TFM selection got '" + GetStr(loadNupkg, "selected_tfm") + "', want '" + wantTfm + "'");

        if (isNet8Variant)
        {
            // 3. Cross-plugin resolution: dotnet.assembly with parent.kind="bundle" referencing zipBndId
            var asmWithBundle = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "inspect" },
                { "payload", appAsm },
                { "cache", true },
                { "parent", new Dictionary<string, object> { { "kind", "bundle" }, { "bundle_id", zipBndId } } }
            });
            Require(Equals(asmWithBundle["ok"], "1"), sess.Label + " dotnet.assembly parent.kind=bundle failed: " + GetStr(asmWithBundle, "error_message"));
            string leasedAsmId = GetStr(asmWithBundle, "asm_id");

            var invCross = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "invoke" },
                { "asm_id", leasedAsmId },
                { "type_name", "CodeExecApp.Runner" },
                { "method", "Ping" },
                { "args", new List<object> { "CrossPlugin" } }
            });
            Require(Equals(invCross["ok"], "1") && GetStr(invCross, "result") == "DepHello:CrossPlugin",
                sess.Label + " cross-plugin bundle invoke mismatch");

            var runAsyncMain = ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object>
            {
                { "action", "run_main" },
                { "asm_id", leasedAsmId },
                { "args", new List<object> { "from-asm" } }
            });
            Require(Equals(runAsyncMain["ok"], "1") && Convert.ToInt32(runAsyncMain["exit_code"]) == 7,
                sess.Label + " dotnet.assembly async Task<int> Main mismatch");

            // Unload bundle while leased -> bundle_in_use (both single and wildcard "*")
            var bndInUse = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
            {
                { "action", "unload" }, { "bundle_id", zipBndId }
            });
            Require(Equals(bndInUse["ok"], "0") && GetStr(bndInUse, "error_code") == "bundle_in_use",
                sess.Label + " expected bundle_in_use while assembly holds lease");

            var wildInUse = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
            {
                { "action", "unload" }, { "bundle_id", "*" }
            });
            Require(Equals(wildInUse["ok"], "0") && GetStr(wildInUse, "error_code") == "bundle_in_use",
                sess.Label + " expected bundle_in_use on bundle_id=* while assembly holds lease");

            // Unload assembly releases bnd_* lease, allowing bundle_id="*" without force to succeed
            ExecPlugin(sess, "dotnet.assembly", new Dictionary<string, object> { { "action", "unload" }, { "asm_id", leasedAsmId } });
            var wildAfterRelease = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
            {
                { "action", "unload" }, { "bundle_id", "*" }
            });
            Require(Equals(wildAfterRelease["ok"], "1") && Convert.ToBoolean(wildAfterRelease["unloaded"]) && Convert.ToInt32(wildAfterRelease["unloaded_count"]) == 2,
                sess.Label + " bundle_id=* after assembly unload failed: " + GetStr(wildAfterRelease, "error_message"));

            var missingBnd = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
            {
                { "action", "inspect" }, { "bundle_id", zipBndId }
            });
            Require(Equals(missingBnd["ok"], "0") && GetStr(missingBnd, "error_code") == "bundle_not_found",
                sess.Label + " expected bundle_not_found after unload, got " + GetStr(missingBnd, "error_code"));
            return;
        }
        else
        {
            ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "unload" }, { "bundle_id", zipBndId } });
        }

        ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "unload" }, { "bundle_id", nupkgBndId } });
    }

#if MONO_HARNESS
    private static void VerifyBundlePluginMono(ConnectorSession sess, string bundlePluginPath, byte[] zipBundle, byte[] nupkgBundle, string workDir)
    {
        LoadPlugin(sess, "dotnet.bundle", bundlePluginPath, false);
        var loadZip = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "load" },
            { "mode", "memory" },
            { "bundle_bytes", zipBundle },
            { "label", "mono-zip" }
        });
        Require(Equals(loadZip["ok"], "1"), "mono bundle load zip failed: " + GetStr(loadZip, "error_message"));
        string zipBndId = GetStr(loadZip, "bundle_id");

        var listAsm = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "list_assemblies" }, { "bundle_id", zipBndId } });
        Require(Equals(listAsm["ok"], "1") && ((List<object>)listAsm["assemblies"]).Count == 2, "mono bundle list_assemblies mismatch");

        var listTypes = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "list_types" }, { "bundle_id", zipBndId }, { "query", "Runner" } });
        Require(Equals(listTypes["ok"], "1") && Convert.ToInt32(listTypes["total_types"]) >= 1, "mono bundle list_types mismatch");

        var listRes = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "list_resources" }, { "bundle_id", zipBndId } });
        Require(Equals(listRes["ok"], "1") && Convert.ToInt32(listRes["total_resources"]) >= 1, "mono bundle list_resources mismatch");

        var invOut = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "invoke" }, { "bundle_id", zipBndId }, { "assembly_name", "MonoExecApp" },
            { "type_name", "MonoExecApp.Runner" }, { "method", "Ping" }, { "args", new List<object> { "MonoBnd" } }
        });
        Require(Equals(invOut["ok"], "1") && GetStr(invOut, "result") == "MonoDep:MonoBnd", "mono bundle invoke mismatch");

        string nupkgPath = Path.Combine(workDir, "MonoExecPkg.1.0.0.nupkg");
        File.WriteAllBytes(nupkgPath, nupkgBundle);
        var loadNupkg = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object>
        {
            { "action", "load" }, { "mode", "disk" }, { "path", nupkgPath }, { "allowed_roots", workDir }
        });
        Require(Equals(loadNupkg["ok"], "1") && GetStr(loadNupkg, "selected_tfm") == "net45",
            "mono nupkg TFM mismatch: " + GetStr(loadNupkg, "selected_tfm"));
        string nupkgBndId = GetStr(loadNupkg, "bundle_id");

        var unlOut = ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "unload" }, { "bundle_id", zipBndId } });
        Require(Equals(unlOut["ok"], "1") && GetStr(unlOut, "resolver_scope") == "appdomain_global" && !Convert.ToBoolean(unlOut["unload_supported"]),
            "mono bundle unload expected resolver_scope=appdomain_global");
        ExecPlugin(sess, "dotnet.bundle", new Dictionary<string, object> { { "action", "unload" }, { "bundle_id", nupkgBndId } });
    }
#endif

    // ==================== Helpers ====================

    private static string ResolvePlatformLibc()
    {
        if (Path.DirectorySeparatorChar == '\\') return "msvcrt.dll";
        if (File.Exists("/System/Library/CoreServices/SystemVersion.plist") || File.Exists("/usr/lib/libSystem.B.dylib"))
        {
            return "libSystem.B.dylib";
        }
        try
        {
            string[] musl = Directory.GetFiles("/lib", "libc.musl-*.so.1");
            if (musl.Length > 0) return Path.GetFileName(musl[0]);
        }
        catch { }
        return "libc.so.6";
    }

    private static string ResolveRoslynPackPath()
    {
        string env = Environment.GetEnvironmentVariable("NOONE_DOTNET_ROSLYN_PACK");
        if (!string.IsNullOrEmpty(env) && File.Exists(env)) return env;
        string home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        if (!string.IsNullOrEmpty(home))
        {
            string p = Path.Combine(home, ".noone", "assets", "dotnet-code-exec", "roslyn-net8", "roslyn-net8.zip");
            if (File.Exists(p)) return p;
        }
        return null;
    }

#if !MONO_HARNESS
    private static byte[] BuildDotNetAssembly(string rootDir, string asmName, bool isExe, Dictionary<string, byte[]> refs, string csSource)
    {
        return BuildTargetAssembly(rootDir, asmName, "net8.0", isExe, refs, csSource);
    }

    private static byte[] BuildTargetAssembly(string rootDir, string asmName, string tfm, bool isExe, Dictionary<string, byte[]> refs, string csSource)
    {
        return BuildTargetAssemblyCore(rootDir, asmName, tfm, isExe, refs, null, csSource);
    }

    private static byte[] BuildDotNetAssemblyWithResource(string rootDir, string asmName, string resPath, string csSource)
    {
        return BuildTargetAssemblyCore(rootDir, asmName, "net8.0", false, null, resPath, csSource);
    }

    private static byte[] BuildTargetAssemblyCore(string rootDir, string asmName, string tfm, bool isExe, Dictionary<string, byte[]> refs, string embeddedResPath, string csSource)
    {
        string projDir = Path.Combine(rootDir, "build_" + asmName + "_" + tfm.Replace('.', '_'));
        string outDir = Path.Combine(projDir, "out");
        Directory.CreateDirectory(projDir);
        StringBuilder refXml = new StringBuilder();
        if (refs != null && refs.Count > 0)
        {
            refXml.Append("  <ItemGroup>\n");
            foreach (KeyValuePair<string, byte[]> kv in refs)
            {
                string rp = Path.Combine(projDir, kv.Key);
                File.WriteAllBytes(rp, kv.Value);
                refXml.Append("    <Reference Include=\"").Append(Path.GetFileNameWithoutExtension(kv.Key)).Append("\"><HintPath>").Append(kv.Key).Append("</HintPath></Reference>\n");
            }
            refXml.Append("  </ItemGroup>\n");
        }
        if (!string.IsNullOrEmpty(embeddedResPath))
        {
            refXml.Append("  <ItemGroup>\n    <EmbeddedResource Include=\"").Append(embeddedResPath).Append("\" />\n  </ItemGroup>\n");
        }
        string outputType = isExe ? "<OutputType>Exe</OutputType>" : "<OutputType>Library</OutputType>";
        string csproj = "<Project Sdk=\"Microsoft.NET.Sdk\">\n"
            + "  <PropertyGroup>\n"
            + "    <TargetFramework>" + tfm + "</TargetFramework>\n"
            + "    <AssemblyName>" + asmName + "</AssemblyName>\n"
            + "    " + outputType + "\n"
            + "    <ImplicitUsings>disable</ImplicitUsings>\n"
            + "    <Nullable>disable</Nullable>\n"
            + "  </PropertyGroup>\n"
            + refXml.ToString()
            + "</Project>\n";
        File.WriteAllText(Path.Combine(projDir, asmName + ".csproj"), csproj, Encoding.UTF8);
        File.WriteAllText(Path.Combine(projDir, asmName + ".cs"), csSource, Encoding.UTF8);
        RunTool("dotnet", "build \"" + projDir + "\" -c Release -o \"" + outDir + "\" --nologo -v quiet", projDir);
        return File.ReadAllBytes(Path.Combine(outDir, asmName + ".dll"));
    }
#else
    private static byte[] CompileWithMcs(string workDir, string asmName, string[] refPaths, string embeddedResPath, string csSource)
    {
        string srcPath = Path.Combine(workDir, asmName + ".cs");
        string outPath = Path.Combine(workDir, asmName + ".dll");
        File.WriteAllText(srcPath, csSource, Encoding.UTF8);
        StringBuilder args = new StringBuilder();
        args.Append("-target:library -out:\"").Append(outPath).Append("\" ");
        if (refPaths != null)
        {
            foreach (string rp in refPaths) args.Append("-r:\"").Append(rp).Append("\" ");
        }
        if (!string.IsNullOrEmpty(embeddedResPath))
        {
            args.Append("-resource:\"").Append(embeddedResPath).Append("\" ");
        }
        args.Append("\"").Append(srcPath).Append("\"");
        RunTool("mcs", args.ToString(), workDir);
        return File.ReadAllBytes(outPath);
    }
#endif

    private static void RunTool(string exe, string arguments, string workDir)
    {
        ProcessStartInfo psi = new ProcessStartInfo(exe, arguments);
        psi.WorkingDirectory = workDir;
        psi.UseShellExecute = false;
        psi.RedirectStandardOutput = true;
        psi.RedirectStandardError = true;
        using (Process p = Process.Start(psi))
        {
            string stdout = p.StandardOutput.ReadToEnd();
            string stderr = p.StandardError.ReadToEnd();
            p.WaitForExit();
            if (p.ExitCode != 0)
            {
                throw new InvalidOperationException(exe + " failed (" + p.ExitCode + "): " + stdout + "\n" + stderr);
            }
        }
    }

    private sealed class ZipEntryInput
    {
        public string Name;
        public byte[] Data;
        public ZipEntryInput(string name, byte[] data) { Name = name; Data = data; }
    }

    private static byte[] BuildStoredZip(List<ZipEntryInput> entries)
    {
        MemoryStream body = new MemoryStream();
        List<byte[]> central = new List<byte[]>();
        uint offset = 0;
        for (int i = 0; i < entries.Count; i++)
        {
            byte[] nb = Encoding.UTF8.GetBytes(entries[i].Name);
            byte[] d = entries[i].Data;
            uint crc = ComputeCrc32(d);

            byte[] lh = new byte[30];
            WriteU32LE(lh, 0, 0x04034B50U);
            WriteU16LE(lh, 4, 20);
            WriteU32LE(lh, 14, crc);
            WriteU32LE(lh, 18, (uint)d.Length);
            WriteU32LE(lh, 22, (uint)d.Length);
            WriteU16LE(lh, 26, (ushort)nb.Length);
            body.Write(lh, 0, lh.Length);
            body.Write(nb, 0, nb.Length);
            body.Write(d, 0, d.Length);

            byte[] ch = new byte[46 + nb.Length];
            WriteU32LE(ch, 0, 0x02014B50U);
            WriteU16LE(ch, 4, 20);
            WriteU16LE(ch, 6, 20);
            WriteU32LE(ch, 16, crc);
            WriteU32LE(ch, 20, (uint)d.Length);
            WriteU32LE(ch, 24, (uint)d.Length);
            WriteU16LE(ch, 28, (ushort)nb.Length);
            WriteU32LE(ch, 42, offset);
            Buffer.BlockCopy(nb, 0, ch, 46, nb.Length);
            central.Add(ch);

            offset += (uint)(lh.Length + nb.Length + d.Length);
        }

        uint cdOffset = offset;
        uint cdSize = 0;
        for (int i = 0; i < central.Count; i++)
        {
            body.Write(central[i], 0, central[i].Length);
            cdSize += (uint)central[i].Length;
        }
        byte[] eocd = new byte[22];
        WriteU32LE(eocd, 0, 0x06054B50U);
        WriteU16LE(eocd, 8, (ushort)entries.Count);
        WriteU16LE(eocd, 10, (ushort)entries.Count);
        WriteU32LE(eocd, 12, cdSize);
        WriteU32LE(eocd, 16, cdOffset);
        body.Write(eocd, 0, eocd.Length);
        return body.ToArray();
    }

    private static uint ComputeCrc32(byte[] data)
    {
        uint crc = 0xFFFFFFFFU;
        for (int i = 0; i < data.Length; i++)
        {
            crc ^= data[i];
            for (int b = 0; b < 8; b++)
            {
                crc = (crc & 1) != 0 ? (crc >> 1) ^ 0xEDB88320U : (crc >> 1);
            }
        }
        return ~crc;
    }

    private static void WriteU16LE(byte[] b, int o, ushort v) { b[o] = (byte)v; b[o + 1] = (byte)(v >> 8); }
    private static void WriteU32LE(byte[] b, int o, uint v) { b[o] = (byte)v; b[o + 1] = (byte)(v >> 8); b[o + 2] = (byte)(v >> 16); b[o + 3] = (byte)(v >> 24); }

    private static byte[] ComputeSha256(byte[] data)
    {
        using (SHA256 sha = SHA256.Create()) return sha.ComputeHash(data);
    }

    private static string HexEncode(byte[] b)
    {
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static string GetStr(Dictionary<string, object> m, string k)
    {
        object v;
        if (m == null || !m.TryGetValue(k, out v) || v == null) return "";
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static void Require(bool cond, string message)
    {
        if (!cond) throw new InvalidOperationException(message);
    }
}
