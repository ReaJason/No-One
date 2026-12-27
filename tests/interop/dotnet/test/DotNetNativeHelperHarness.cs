using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;

public static class DotNetNativeHelperHarness
{
    private sealed class ProbeHostHook
    {
        public int Calls;
        public override bool Equals(object obj)
        {
            Calls++;
            return false;
        }
        public override int GetHashCode() { return 1; }
    }

    public static int Main(string[] args)
    {
        if (args.Length < 5)
        {
            Console.Error.WriteLine("Usage: DotNetNativeHelperHarness <NoOneConnector.dll> <NoOneConnector_net8.dll> <DotNetNativeHelperPlugin.dll> <DotNetNativeHelperPlugin_net8.dll> <noone-native-helper>");
            return 2;
        }

        string connNet35Path = args[0];
        string connNet8Path = args[1];
        string helperPlugin35Path = args[2];
        string helperPlugin8Path = args[3];
        string nativeHelperBinPath = args[4];

        byte[] helperBin = File.ReadAllBytes(nativeHelperBinPath);
        string helperSha = Convert.ToHexString(SHA256.HashData(helperBin)).ToLowerInvariant();

        string expectedOs = ExpectedNormalizedOs();
        string expectedArch = ExpectedConnectorArch();
        string expectedHelperArch = ExpectedNormalizedArch();
        string expectedBits = IntPtr.Size == 8 ? "64" : "32";

        VerifyConnectorRuntimeAndPluginLifecycle(connNet35Path, helperPlugin35Path, helperBin, helperSha, expectedOs, expectedArch, expectedHelperArch, expectedBits, "net35");
        VerifyConnectorRuntimeAndPluginLifecycle(connNet8Path, helperPlugin8Path, helperBin, helperSha, expectedOs, expectedArch, expectedHelperArch, expectedBits, "net8");

        VerifyPluginDirect(helperPlugin35Path, helperBin, helperSha, expectedOs, expectedHelperArch, expectedBits, "net35");
        VerifyPluginDirect(helperPlugin8Path, helperBin, helperSha, expectedOs, expectedHelperArch, expectedBits, "net8");

        Console.WriteLine("Verified NoOneConnector RuntimeInfo, DotNetNativeHelperPlugin (net35 & net8), and real RTHP native helper (" + expectedOs + "/" + expectedHelperArch + "-" + expectedBits + ")");
        return 0;
    }

    private static string ExpectedNormalizedOs()
    {
        if (RuntimeInformation.IsOSPlatform(OSPlatform.Windows)) return "windows";
        if (RuntimeInformation.IsOSPlatform(OSPlatform.OSX)) return "darwin";
        if (RuntimeInformation.IsOSPlatform(OSPlatform.Linux)) return "linux";
        return "unknown";
    }

    private static string ExpectedConnectorArch()
    {
        return RuntimeInformation.ProcessArchitecture switch
        {
            Architecture.X64 => "amd64",
            Architecture.X86 => "x86",
            Architecture.Arm64 => "arm64",
            _ => RuntimeInformation.ProcessArchitecture.ToString().ToLowerInvariant()
        };
    }

    private static string ExpectedNormalizedArch()
    {
        return RuntimeInformation.ProcessArchitecture switch
        {
            Architecture.X64 => "x86_64",
            Architecture.X86 => "x86",
            Architecture.Arm64 => "aarch64",
            _ => RuntimeInformation.ProcessArchitecture.ToString().ToLowerInvariant()
        };
    }

    private static Dictionary<string, object> RoundTrip(
        object connector,
        MethodInfo handleFrame,
        MethodInfo encodeMap,
        MethodInfo decodeMap,
        Dictionary<string, object> request)
    {
        byte[] plain = (byte[])encodeMap.Invoke(null, new object[] { request });
        byte[] wire = TestWire.Pack(connector, 0, plain);
        byte[] respWire = (byte[])handleFrame.Invoke(connector, new object[] { wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        if (respWire == null) throw new InvalidOperationException("connector returned null response");
        byte[] respPlain = TestWire.Unpack(connector, respWire, 0);
        return (Dictionary<string, object>)decodeMap.Invoke(null, new object[] { respPlain });
    }

    private static Dictionary<string, object> Handshake(
        object connector,
        MethodInfo handleFrame,
        MethodInfo encodeMap,
        MethodInfo decodeMap)
    {
        var req = new Dictionary<string, object> { { "op", "handshake" }, { "ver", 4 } };
        byte[] plain = (byte[])encodeMap.Invoke(null, new object[] { req });
        byte[] wire = TestWire.Pack(connector, 1, plain);
        byte[] respWire = (byte[])handleFrame.Invoke(connector, new object[] { wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        if (respWire == null) throw new InvalidOperationException("connector returned null handshake");
        byte[] respPlain = TestWire.Unpack(connector, respWire, 1);
        return (Dictionary<string, object>)decodeMap.Invoke(null, new object[] { respPlain });
    }

    private static string UploadBlob(
        object connector,
        MethodInfo handleFrame,
        MethodInfo encodeMap,
        MethodInfo decodeMap,
        byte[] data,
        string label)
    {
        byte[] sha = SHA256.HashData(data);
        var beginResp = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
        {
            { "op", "blob_begin" },
            { "total_size", data.Length },
            { "sha256", sha }
        });
        Require(Equals(beginResp["status"], "ok"), label + " blob_begin failed: " + beginResp.GetValueOrDefault("error"));
        string blobId = Convert.ToString(beginResp["blob_id"]);
        int maxChunk = Convert.ToInt32(beginResp["max_chunk_bytes"]);
        int chunkSize = Math.Min(maxChunk, 32768);
        int offset = 0;
        bool ready = false;
        while (offset < data.Length)
        {
            int len = Math.Min(chunkSize, data.Length - offset);
            byte[] chunk = new byte[len];
            Buffer.BlockCopy(data, offset, chunk, 0, len);
            var appResp = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "blob_append" },
                { "blob_id", blobId },
                { "offset", offset },
                { "chunk", chunk }
            });
            Require(Equals(appResp["status"], "ok"), label + " blob_append failed: " + appResp.GetValueOrDefault("error"));
            offset += len;
            ready = Convert.ToBoolean(appResp["ready"]);
        }
        Require(ready, label + " blob_append did not mark blob ready");
        return blobId;
    }

    private static void VerifyConnectorRuntimeAndPluginLifecycle(
        string connectorPath,
        string pluginPath,
        byte[] helperBin,
        string helperSha,
        string expectedOs,
        string expectedConnectorArch,
        string expectedHelperArch,
        string expectedBits,
        string label)
    {
        Assembly connAsm = Assembly.Load(File.ReadAllBytes(connectorPath));
        Type connType = connAsm.GetType("NoOneConnector", true);
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(i + 1);
        var hostHook = new ProbeHostHook();
        object connector = Activator.CreateInstance(connType, new object[] { psk, null, 0, hostHook });
        MethodInfo handleFrame = connType.GetMethod("HandleInboundFrame");
        MethodInfo encodeMap = connType.GetMethod("EncodeMap");
        MethodInfo decodeMap = connType.GetMethod("DecodeMap");

        var hs = Handshake(connector, handleFrame, encodeMap, decodeMap);
        Require(Equals(hs["status"], "ok"), label + " handshake failed");
        var rt = (Dictionary<string, object>)hs["runtime"];
        string os = Convert.ToString(rt["os"]);
        string arch = Convert.ToString(rt["arch"]);
        Require(os.IndexOf(expectedOs, StringComparison.OrdinalIgnoreCase) >= 0,
            label + " RuntimeInfo os mismatch: got '" + os + "' want containing '" + expectedOs + "'");
        Require(string.Equals(arch, expectedConnectorArch, StringComparison.Ordinal),
            label + " RuntimeInfo arch mismatch: got '" + arch + "' want '" + expectedConnectorArch + "'");

        byte[] pluginBytes = File.ReadAllBytes(pluginPath);
        byte[] pluginSha = SHA256.HashData(pluginBytes);
        string workRoot = Path.Combine(Path.GetTempPath(), "noone-conn-nh-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(workRoot);
        try
        {
            var loadReq = new Dictionary<string, object>
            {
                { "op", "plugin_load" },
                { "plugin_id", "dotnet.native_loader.helper" },
                { "plugin_ver", "1.0.0" },
                { "payload", pluginBytes },
                { "sha256", pluginSha }
            };
            var loadResp = RoundTrip(connector, handleFrame, encodeMap, decodeMap, loadReq);
            Require(Equals(loadResp["status"], "ok"), label + " plugin_load failed: " + loadResp.GetValueOrDefault("error"));

            var probeArgs = new Dictionary<string, object>
            {
                { "action", Encoding.UTF8.GetBytes("native_probe") },
                { "allowed_roots", Encoding.UTF8.GetBytes(workRoot) },
                { "verify_helper", Encoding.UTF8.GetBytes("1") },
                { "helper_bytes", helperBin },
                { "helper_sha256", Encoding.UTF8.GetBytes(helperSha) }
            };
            var execResp = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "plugin_exec" },
                { "plugin_id", "dotnet.native_loader.helper" },
                { "plugin_ver", "1.0.0" },
                { "args", probeArgs }
            });
            Require(Equals(execResp["status"], "ok"), label + " connector native_probe failed");
            var data = (Dictionary<string, object>)execResp["data"];
            Require(Equals(data["ok"], "1"), label + " native_probe data ok!=1: " + data.GetValueOrDefault("error_message"));
            Require(Equals(data["target_os"], expectedOs), label + " target_os mismatch");
            Require(Equals(data["target_arch"], expectedHelperArch), label + " target_arch mismatch");
            Require(Equals(data["target_bits"], expectedBits), label + " target_bits mismatch");
            Require(Convert.ToString(data["stdout"]).Contains("HELPER_OK"), label + " missing HELPER_OK");

            string stagedHelperPath = Convert.ToString(data["helper_path"]);
            Require(File.Exists(stagedHelperPath), label + " staged helper missing: " + stagedHelperPath);

            // Verify blob_stage (helper_blob_id + payload_blob_id) and in_process shellcode execution via connector hostCtx.
            string helperBlobId = UploadBlob(connector, handleFrame, encodeMap, decodeMap, helperBin, label + " helper_blob");
            byte[] ret42 = BuildExit42Shellcode(expectedHelperArch);
            string payloadBlobId = UploadBlob(connector, handleFrame, encodeMap, decodeMap, ret42, label + " payload_blob");

            var blobHelperExec = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "plugin_exec" },
                { "plugin_id", "dotnet.native_loader.helper" },
                { "plugin_ver", "1.0.0" },
                { "args", new Dictionary<string, object>
                {
                    { "action", Encoding.UTF8.GetBytes("exec_shellcode") },
                    { "execution_mode", Encoding.UTF8.GetBytes("helper") },
                    { "declared_os", Encoding.UTF8.GetBytes(expectedOs) },
                    { "declared_arch", Encoding.UTF8.GetBytes(expectedHelperArch) },
                    { "declared_bits", Encoding.UTF8.GetBytes(expectedBits) },
                    { "allowed_roots", Encoding.UTF8.GetBytes(workRoot) },
                    { "helper_blob_id", Encoding.UTF8.GetBytes(helperBlobId) },
                    { "helper_sha256", Encoding.UTF8.GetBytes(helperSha) },
                    { "payload_blob_id", Encoding.UTF8.GetBytes(payloadBlobId) }
                } }
            });
            Require(Equals(blobHelperExec["status"], "ok"), label + " connector blob_stage helper shellcode failed");
            var blobHelperData = (Dictionary<string, object>)blobHelperExec["data"];
            Require(Equals(blobHelperData["ok"], "1") && Equals(blobHelperData["exit_code"], "42") && Equals(blobHelperData["execution_mode"], "helper"),
                label + " blob_stage helper shellcode mismatch: " + blobHelperData.GetValueOrDefault("error_message"));

            var unconfirmedInProc = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "plugin_exec" },
                { "plugin_id", "dotnet.native_loader.helper" },
                { "plugin_ver", "1.0.0" },
                { "args", new Dictionary<string, object>
                {
                    { "action", Encoding.UTF8.GetBytes("exec_shellcode") },
                    { "execution_mode", Encoding.UTF8.GetBytes("in_process") },
                    { "declared_os", Encoding.UTF8.GetBytes(expectedOs) },
                    { "declared_arch", Encoding.UTF8.GetBytes(expectedHelperArch) },
                    { "declared_bits", Encoding.UTF8.GetBytes(expectedBits) },
                    { "payload", ret42 }
                } }
            });
            Require(Equals(unconfirmedInProc["status"], "ok"), label + " unconfirmed in_process RPC failed");
            var unconfData = (Dictionary<string, object>)unconfirmedInProc["data"];
            Require(Equals(unconfData["ok"], "0") && Equals(unconfData["error_code"], "invalid_argument"),
                label + " unconfirmed in_process expected invalid_argument");

            string inProcBlobId = UploadBlob(connector, handleFrame, encodeMap, decodeMap, ret42, label + " inproc_blob");
            var inProcExec = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "plugin_exec" },
                { "plugin_id", "dotnet.native_loader.helper" },
                { "plugin_ver", "1.0.0" },
                { "args", new Dictionary<string, object>
                {
                    { "action", Encoding.UTF8.GetBytes("exec_shellcode") },
                    { "execution_mode", Encoding.UTF8.GetBytes("in_process") },
                    { "confirm_in_process", Encoding.UTF8.GetBytes("1") },
                    { "declared_os", Encoding.UTF8.GetBytes(expectedOs) },
                    { "declared_arch", Encoding.UTF8.GetBytes(expectedHelperArch) },
                    { "declared_bits", Encoding.UTF8.GetBytes(expectedBits) },
                    { "payload_blob_id", Encoding.UTF8.GetBytes(inProcBlobId) }
                } }
            });
            Require(Equals(inProcExec["status"], "ok"), label + " connector in_process shellcode failed");
            var inProcData = (Dictionary<string, object>)inProcExec["data"];
            bool darwinArm64MemProtect = expectedOs == "darwin" && expectedHelperArch == "aarch64"
                && Equals(inProcData["ok"], "0") && Equals(inProcData["error_code"], "mem_protect");
            Require(darwinArm64MemProtect || (Equals(inProcData["ok"], "1") && Equals(inProcData["execution_mode"], "in_process") && Equals(inProcData["exit_code"], "42")),
                label + " in_process shellcode mismatch: " + inProcData.GetValueOrDefault("error_code") + " " + inProcData.GetValueOrDefault("error_message"));

            var unloadResp = RoundTrip(connector, handleFrame, encodeMap, decodeMap, new Dictionary<string, object>
            {
                { "op", "plugin_unload" },
                { "plugin_id", "dotnet.native_loader.helper" }
            });
            Require(Equals(unloadResp["status"], "ok") && Convert.ToInt32(unloadResp["unloaded"]) == 1,
                label + " plugin_unload failed (must not be marked internal)");
            Require(!File.Exists(stagedHelperPath), label + " plugin_unload did not clean up staged helper directory");
        }
        finally
        {
            try { if (Directory.Exists(workRoot)) Directory.Delete(workRoot, true); } catch { }
        }
    }

    private static void VerifyPluginDirect(
        string pluginPath,
        byte[] helperBin,
        string helperSha,
        string expectedOs,
        string expectedArch,
        string expectedBits,
        string label)
    {
        Assembly asm = Assembly.Load(File.ReadAllBytes(pluginPath));
        object plugin = asm.CreateInstance("NoOnePlugin");
        Require(plugin != null, label + " failed to instantiate NoOnePlugin");

        string sandbox = Path.Combine(Path.GetTempPath(), "noone-nh-sandbox-" + Guid.NewGuid().ToString("N"));
        string allowedRoot = Path.Combine(sandbox, "allowed");
        string outsideRoot = Path.Combine(sandbox, "outside");
        Directory.CreateDirectory(allowedRoot);
        Directory.CreateDirectory(outsideRoot);

        try
        {
            // 1. native_status before staging
            var statusOut = Exec(plugin, new Dictionary<string, object> { { "action", "native_status" } });
            Require(Equals(statusOut["ok"], "1") && Equals(statusOut["helper_staged"], "0"), label + " initial native_status mismatch");

            // 2. native_probe with staging_dir outside allowed_roots -> path_not_allowed
            var escapeProbe = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "native_probe" },
                { "allowed_roots", allowedRoot },
                { "staging_dir", outsideRoot }
            });
            Require(Equals(escapeProbe["ok"], "0") && Equals(escapeProbe["error_code"], "path_not_allowed"),
                label + " out-of-roots staging_dir was not rejected");

            // 3. native_probe omitting staging_dir selects inside allowed_roots (not Path.GetTempPath) and verifies helper
            var probeOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "native_probe" },
                { "allowed_roots", allowedRoot },
                { "verify_helper", "1" },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(probeOut["ok"], "1"), label + " native_probe failed: " + probeOut.GetValueOrDefault("error_message"));
            Require(Equals(probeOut["staging_writable"], "1"), label + " staging_writable!=1");
            Require(Equals(probeOut["helper_staged"], "1"), label + " helper_staged!=1");
            Require(Convert.ToString(probeOut["stdout"]).Contains("HELPER_OK"), label + " probe stdout missing HELPER_OK");

            string canonAllowed = ResolveRealPathForTest(allowedRoot);
            string probeStaging = Convert.ToString(probeOut["staging_dir"]);
            Require(probeStaging.Equals(canonAllowed, StringComparison.OrdinalIgnoreCase),
                label + " probe selected unexpected staging_dir: " + probeStaging + " vs " + canonAllowed);

            // 4. native_status after staging
            statusOut = Exec(plugin, new Dictionary<string, object> { { "action", "native_status" } });
            Require(Equals(statusOut["ok"], "1") && Equals(statusOut["helper_staged"], "1") && Equals(statusOut["helper_sha256"], helperSha),
                label + " staged native_status mismatch");

            // 5. platform_mismatch rejection
            var mismatchOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs == "linux" ? "darwin" : "linux" },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", new byte[] { 0xc3 } },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(mismatchOut["ok"], "0") && Equals(mismatchOut["error_code"], "platform_mismatch"),
                label + " platform_mismatch was not rejected");

            // 6. Valid host-arch shellcode returning exit code 42
            byte[] ret42 = BuildExit42Shellcode(expectedArch);
            var okOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", ret42 },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(okOut["ok"], "1") && Equals(okOut["exit_code"], "42") && Equals(okOut["crashed"], "0") && Equals(okOut["timed_out"], "0"),
                label + " exit42 shellcode failed: ok=" + okOut.GetValueOrDefault("ok") + " exit=" + okOut.GetValueOrDefault("exit_code") + " err=" + okOut.GetValueOrDefault("error_message"));

            // 6b. in_process shellcode requires confirm_in_process and returns exit_code=42 when confirmed
            var noConfirmInProc = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "execution_mode", "in_process" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", ret42 }
            });
            Require(Equals(noConfirmInProc["ok"], "0") && Equals(noConfirmInProc["error_code"], "invalid_argument"),
                label + " direct unconfirmed in_process expected invalid_argument");

            var directInProc = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "execution_mode", "in_process" },
                { "confirm_in_process", "true" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", ret42 }
            });
            bool directDarwinArm64MemProtect = expectedOs == "darwin" && expectedArch == "aarch64"
                && Equals(directInProc["ok"], "0") && Equals(directInProc["error_code"], "mem_protect");
            Require(directDarwinArm64MemProtect || (Equals(directInProc["ok"], "1") && Equals(directInProc["execution_mode"], "in_process") && Equals(directInProc["exit_code"], "42")),
                label + " direct in_process shellcode failed: " + directInProc.GetValueOrDefault("error_code") + " " + directInProc.GetValueOrDefault("error_message"));

            // 7. Crashing shellcode sets crashed="1" without crashing host process
            byte[] crashCode = BuildCrashShellcode(expectedArch);
            var crashOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", crashCode },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(crashOut["crashed"], "1") && Equals(crashOut["timed_out"], "0"),
                label + " crash shellcode did not report crashed=1 (exit=" + crashOut.GetValueOrDefault("exit_code") + ")");

            // 8. Infinite-loop shellcode times out within timeout_ms
            byte[] loopCode = BuildLoopShellcode(expectedArch);
            var loopOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload", loopCode },
                { "timeout_ms", "250" },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(loopOut["ok"], "0") && Equals(loopOut["error_code"], "timeout") && Equals(loopOut["timed_out"], "1"),
                label + " infinite-loop timeout failed: code=" + loopOut.GetValueOrDefault("error_code"));

            // 9. 160 KiB combined output truncation (when shellcode write-loop exists for host OS/arch)
            byte[] floodCode = BuildStdoutFloodShellcode(expectedOs, expectedArch);
            if (floodCode != null)
            {
                var floodOut = Exec(plugin, new Dictionary<string, object>
                {
                    { "action", "exec_shellcode" },
                    { "declared_os", expectedOs },
                    { "declared_arch", expectedArch },
                    { "declared_bits", expectedBits },
                    { "payload", floodCode },
                    { "arg_bytes", Encoding.ASCII.GetBytes(new string('A', 32768)) },
                    { "allowed_roots", allowedRoot },
                    { "helper_bytes", helperBin },
                    { "helper_sha256", helperSha }
                });
                Require(Equals(floodOut["ok"], "1") && Equals(floodOut["truncated"], "1") && Equals(floodOut["output_bytes"], (160 * 1024).ToString()),
                    label + " 160 KiB truncation failed: trunc=" + floodOut.GetValueOrDefault("truncated") + " bytes=" + floodOut.GetValueOrDefault("output_bytes"));
            }

            // 10. Symlink & allowed_roots escape check for payload_path & inspect_pe_file
            string outsidePayload = Path.Combine(outsideRoot, "outside.bin");
            File.WriteAllBytes(outsidePayload, ret42);
            string symlinkFile = Path.Combine(allowedRoot, "link.bin");
            File.CreateSymbolicLink(symlinkFile, outsidePayload);

            var symPayloadOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload_path", symlinkFile },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(symPayloadOut["ok"], "0") && Equals(symPayloadOut["error_code"], "path_not_allowed"),
                label + " symlink payload_path escape was not blocked");

            string symlinkDir = Path.Combine(allowedRoot, "linkdir");
            Directory.CreateSymbolicLink(symlinkDir, outsideRoot);
            var symDirProbeOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "native_probe" },
                { "staging_dir", Path.Combine(symlinkDir, "sub") },
                { "allowed_roots", allowedRoot }
            });
            Require(Equals(symDirProbeOut["ok"], "0") && Equals(symDirProbeOut["error_code"], "path_not_allowed"),
                label + " symlinked-ancestor staging_dir escape was not blocked");

            string danglingLink = Path.Combine(allowedRoot, "dangling.bin");
            File.CreateSymbolicLink(danglingLink, Path.Combine(outsideRoot, "missing.bin"));
            var danglingOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "exec_shellcode" },
                { "declared_os", expectedOs },
                { "declared_arch", expectedArch },
                { "declared_bits", expectedBits },
                { "payload_path", danglingLink },
                { "allowed_roots", allowedRoot },
                { "helper_bytes", helperBin },
                { "helper_sha256", helperSha }
            });
            Require(Equals(danglingOut["ok"], "0") && Equals(danglingOut["error_code"], "path_not_allowed"),
                label + " dangling symlink payload_path was not blocked");

            string pe64Path = Path.Combine(allowedRoot, "test64.dll");
            File.WriteAllBytes(pe64Path, BuildMinimalPe(0x8664));
            var pe64Out = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "inspect_pe_file" },
                { "payload_path", pe64Path },
                { "allowed_roots", allowedRoot }
            });
            Require(Equals(pe64Out["ok"], "1") && Equals(pe64Out["pe_arch"], "x86_64"), label + " inspect_pe_file x64 failed");

            string pe32Path = Path.Combine(allowedRoot, "test32.dll");
            File.WriteAllBytes(pe32Path, BuildMinimalPe(0x014c));
            var pe32Out = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "inspect_pe_file" },
                { "payload_path", pe32Path },
                { "allowed_roots", allowedRoot }
            });
            Require(Equals(pe32Out["ok"], "1") && Equals(pe32Out["pe_arch"], "x86"), label + " inspect_pe_file x86 failed");

            var symPeOut = Exec(plugin, new Dictionary<string, object>
            {
                { "action", "inspect_pe_file" },
                { "payload_path", symlinkFile },
                { "allowed_roots", allowedRoot }
            });
            Require(Equals(symPeOut["ok"], "0") && Equals(symPeOut["error_code"], "path_not_allowed"),
                label + " symlink inspect_pe_file escape was not blocked");

            // 11. exec_pe on non-Windows returns unsupported_platform
            if (expectedOs != "windows")
            {
                var execPeOut = Exec(plugin, new Dictionary<string, object>
                {
                    { "action", "exec_pe" },
                    { "payload", BuildMinimalPe(0x8664) },
                    { "allowed_roots", allowedRoot },
                    { "helper_bytes", helperBin },
                    { "helper_sha256", helperSha }
                });
                Require(Equals(execPeOut["ok"], "0") && Equals(execPeOut["error_code"], "unsupported_platform"),
                    label + " exec_pe on non-Windows did not return unsupported_platform");
            }

            // 12. close cleans up staged rt-hlp-* directories
            string stagedDir = Path.GetDirectoryName(Convert.ToString(probeOut["helper_path"]));
            Require(plugin.Equals(new object[] { "close" }), label + " close returned false");
            Require(!Directory.Exists(stagedDir), label + " close did not delete staged dir: " + stagedDir);
        }
        finally
        {
            try { if (Directory.Exists(sandbox)) Directory.Delete(sandbox, true); } catch { }
        }
    }

    private static Dictionary<string, object> Exec(object plugin, Dictionary<string, object> args)
    {
        var output = new Dictionary<string, object>();
        Require(plugin.Equals(new object[] { "exec", args, output }), "plugin.Equals(exec) returned false");
        return output;
    }

    private static string ResolveRealPathForTest(string dir)
    {
        string full = Path.GetFullPath(dir);
        string root = Path.GetPathRoot(full);
        string rel = full.Substring(root.Length);
        string[] segs = rel.Split(new char[] { Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar }, StringSplitOptions.RemoveEmptyEntries);
        string cur = new DirectoryInfo(root).ResolveLinkTarget(true)?.FullName ?? root;
        foreach (string seg in segs)
        {
            string next = Path.Combine(cur, seg);
            cur = new DirectoryInfo(next).ResolveLinkTarget(true)?.FullName ?? next;
        }
        return Path.GetFullPath(cur).TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);
    }

    private static byte[] BuildExit42Shellcode(string arch)
    {
        if (arch == "aarch64")
        {
            return new byte[] { 0x40, 0x05, 0x80, 0x52, 0xc0, 0x03, 0x5f, 0xd6 };
        }
        return new byte[] { 0xb8, 0x2a, 0x00, 0x00, 0x00, 0xc3 };
    }

    private static byte[] BuildCrashShellcode(string arch)
    {
        if (arch == "aarch64")
        {
            // mov x0, #0; ldr x0, [x0]
            return new byte[] { 0x00, 0x00, 0x80, 0xd2, 0x00, 0x00, 0x40, 0xf9 };
        }
        // xor eax, eax; mov eax, [rax]
        return new byte[] { 0x31, 0xc0, 0x8b, 0x00 };
    }

    private static byte[] BuildLoopShellcode(string arch)
    {
        if (arch == "aarch64")
        {
            return new byte[] { 0x00, 0x00, 0x00, 0x14 };
        }
        return new byte[] { 0xeb, 0xfe };
    }

    private static byte[] BuildStdoutFloodShellcode(string os, string arch)
    {
        if (os == "darwin" && arch == "aarch64")
        {
            // mov x9, x0; mov x10, x1; mov w11, #6;
            // loop: mov w0, #1; mov x1, x9; mov x2, x10; mov w16, #4; svc #0x80; subs w11, w11, #1; b.ne loop;
            // mov w0, #0; ret
            return new byte[]
            {
                0xe9, 0x03, 0x00, 0xaa, // mov x9, x0
                0xea, 0x03, 0x01, 0xaa, // mov x10, x1
                0xcb, 0x00, 0x80, 0x52, // mov w11, #6
                0x20, 0x00, 0x80, 0x52, // mov w0, #1
                0xe1, 0x03, 0x09, 0xaa, // mov x1, x9
                0xe2, 0x03, 0x0a, 0xaa, // mov x2, x10
                0x90, 0x00, 0x80, 0x52, // mov w16, #4
                0x01, 0x10, 0x00, 0xd4, // svc #0x80
                0x6b, 0x05, 0x00, 0x71, // subs w11, w11, #1
                0x41, 0xff, 0xff, 0x54, // b.ne -24 (0x18 bytes back -> mov w0, #1)
                0x00, 0x00, 0x80, 0x52, // mov w0, #0
                0xc0, 0x03, 0x5f, 0xd6  // ret
            };
        }
        if (os == "linux" && arch == "x86_64")
        {
            // mov r8, rdi; mov r9, rsi; mov r10d, 6
            // loop: mov eax, 1; mov edi, 1; mov rsi, r8; mov rdx, r9; syscall; dec r10d; jnz loop
            // xor eax, eax; ret
            return new byte[]
            {
                0x49, 0x89, 0xf8,
                0x49, 0x89, 0xf1,
                0x41, 0xba, 0x06, 0x00, 0x00, 0x00,
                0xb8, 0x01, 0x00, 0x00, 0x00,
                0xbf, 0x01, 0x00, 0x00, 0x00,
                0x4c, 0x89, 0xc6,
                0x4c, 0x89, 0xca,
                0x0f, 0x05,
                0x41, 0xff, 0xca,
                0x75, 0xe9,
                0x31, 0xc0,
                0xc3
            };
        }
        if (os == "linux" && arch == "aarch64")
        {
            return new byte[]
            {
                0xe9, 0x03, 0x00, 0xaa, // mov x9, x0
                0xea, 0x03, 0x01, 0xaa, // mov x10, x1
                0xcb, 0x00, 0x80, 0x52, // mov w11, #6
                0x20, 0x00, 0x80, 0x52, // mov w0, #1
                0xe1, 0x03, 0x09, 0xaa, // mov x1, x9
                0xe2, 0x03, 0x0a, 0xaa, // mov x2, x10
                0x08, 0x08, 0x80, 0xd2, // mov x8, #64
                0x01, 0x00, 0x00, 0xd4, // svc #0
                0x6b, 0x05, 0x00, 0x71, // subs w11, w11, #1
                0x41, 0xff, 0xff, 0x54, // b.ne loop
                0x00, 0x00, 0x80, 0x52, // mov w0, #0
                0xc0, 0x03, 0x5f, 0xd6  // ret
            };
        }
        return null;
    }

    private static byte[] BuildMinimalPe(ushort machine)
    {
        byte[] buf = new byte[256];
        buf[0] = (byte)'M';
        buf[1] = (byte)'Z';
        buf[60] = 0x80;
        buf[0x80] = (byte)'P';
        buf[0x81] = (byte)'E';
        buf[0x84] = (byte)(machine & 0xFF);
        buf[0x85] = (byte)((machine >> 8) & 0xFF);
        return buf;
    }

    private static void Require(bool cond, string message)
    {
        if (!cond) throw new InvalidOperationException(message);
    }
}
