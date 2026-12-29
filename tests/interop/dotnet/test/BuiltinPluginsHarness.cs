using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

public static class BuiltinPluginsHarness
{
    public static int Main(string[] args)
    {
        string root = Path.Combine(Path.GetTempPath(), "noone-dotnet-plugins-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(root);
        try
        {
            string file = Path.Combine(root, "sample.bin");
            byte[] expected = new byte[] { 0, 1, 2, 3, 4, 5, 254, 255 };
            File.WriteAllBytes(file, expected);
            foreach (string path in args)
            {
                Assembly assembly = Assembly.Load(File.ReadAllBytes(path));
                object plugin = assembly.CreateInstance("NoOnePlugin");
                var argsMap = new Dictionary<string, object> { { "path", root }, { "allowed_roots", root }, { "page", 1 }, { "page_size", 10 } };
                var output = new Dictionary<string, object>();
                if (path.IndexOf("FsManager", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap["action"] = "list";
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !(output["entries"] is string)) return 2;
                    argsMap = new Dictionary<string, object> { { "action", "read" }, { "path", file }, { "allowed_roots", root }, { "offset", 2L }, { "limit", 4 } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !(output["content"] is byte[]) || !(output["file_size"] is long)) return 3;
                    if (((byte[])output["content"]).Length != 4) return 4;
                    argsMap = new Dictionary<string, object> { { "path", file }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "stream", "fs.download", argsMap, new Sink() })) { Console.Error.WriteLine("stream fs failed"); return 5; }

                    // Verify fs.manager copy action
                    string copyTag = Path.GetFileNameWithoutExtension(path);
                    string copyDst = Path.Combine(root, "copy_" + copyTag + ".bin");
                    argsMap = new Dictionary<string, object> { { "action", "copy" }, { "path", file }, { "new_path", copyDst }, { "overwrite", "0" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "1") || !Equals(output["copied_files"], "1"))
                    {
                        Console.Error.WriteLine("fs.manager copy file failed: " + copyTag);
                        return 44;
                    }
                    byte[] copiedRaw = File.ReadAllBytes(copyDst);
                    if (copiedRaw.Length != expected.Length || copiedRaw[7] != 255) return 45;
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "already_exists")) return 46;
                    argsMap["overwrite"] = "1";
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "1")) return 47;

                    string srcDir = Path.Combine(root, "copy_src_" + copyTag);
                    Directory.CreateDirectory(Path.Combine(srcDir, "sub"));
                    File.WriteAllText(Path.Combine(srcDir, "sub", "item.txt"), "dotnet-copy-tree");
                    string dstDir = Path.Combine(root, "copy_parent_" + copyTag, "dst");
                    argsMap = new Dictionary<string, object> { { "action", "copy" }, { "path", srcDir }, { "new_path", dstDir }, { "recursive", "1" }, { "create_parents", "1" }, { "overwrite", "0" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "1") || !Equals(output["copied_files"], "1")) return 48;
                    if (File.ReadAllText(Path.Combine(dstDir, "sub", "item.txt")) != "dotnet-copy-tree") return 49;

                    argsMap = new Dictionary<string, object> { { "action", "copy" }, { "path", srcDir }, { "new_path", Path.Combine(srcDir, "nested_self") }, { "recursive", "1" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "invalid_argument")) return 50;

                    argsMap = new Dictionary<string, object> { { "action", "copy" }, { "path", file }, { "new_path", "/noone-outside-dotnet/copy.bin" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "permission_denied")) return 51;

                    // Verify fs.manager v1.4.0 upload/download enhancements (node_id, expected_node_id, staging_mode, chunk_md5, with_chunk_md5, mtime)
                    string v14Tag = copyTag + "_" + Guid.NewGuid().ToString("N").Substring(0, 8);
                    string v14Uid = "u_" + v14Tag;
                    argsMap = new Dictionary<string, object> { { "action", "upload" }, { "upload_id", v14Uid }, { "probe", "1" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || !Equals(OutStr(output, "exists"), "0"))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 probe failed: " + copyTag);
                        return 140;
                    }
                    string nodeId = OutStr(output, "node_id");
                    if (nodeId.Length != 16)
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 invalid node_id: '" + nodeId + "'");
                        return 141;
                    }
                    string wrongNodeId = (nodeId[0] == '0' ? "1" : "0") + nodeId.Substring(1);
                    argsMap = new Dictionary<string, object> { { "action", "upload" }, { "upload_id", v14Uid }, { "probe", "1" }, { "expected_node_id", wrongNodeId } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "node_mismatch"))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 expected node_mismatch: " + OutStr(output, "error_code"));
                        return 142;
                    }

                    string targetDirUplPath = Path.Combine(root, "v14_target_" + v14Tag + ".bin");
                    string targetDirPartPath = Path.Combine(root, ".upl-" + v14Uid + ".part");
                    byte[] c1 = Encoding.UTF8.GetBytes("hello-chunk-1-");
                    byte[] c2 = Encoding.UTF8.GetBytes("world-chunk-2");
                    string c1Md5 = Convert.ToHexString(MD5.HashData(c1)).ToLowerInvariant();
                    string c2Md5 = Convert.ToHexString(MD5.HashData(c2)).ToLowerInvariant();

                    // Corrupted chunk_md5 must fail before touching disk
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", targetDirUplPath }, { "upload_id", v14Uid },
                        { "staging_mode", "target_dir" }, { "offset", 0L }, { "is_last", "0" },
                        { "chunk", c1 }, { "chunk_len", c1.Length }, { "chunk_md5", "00000000000000000000000000000000" },
                        { "expected_node_id", nodeId }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "chunk_corrupted") || File.Exists(targetDirPartPath))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 expected chunk_corrupted without disk write");
                        return 143;
                    }

                    // Upload chunk 1 with target_dir staging_mode and valid chunk_md5
                    argsMap["chunk_md5"] = c1Md5;
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || !Equals(OutStr(output, "node_id"), nodeId) || !File.Exists(targetDirPartPath))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 target_dir chunk1 failed: " + OutStr(output, "error_message"));
                        return 144;
                    }

                    // Probe target_dir session
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", targetDirUplPath }, { "upload_id", v14Uid },
                        { "staging_mode", "target_dir" }, { "probe", "1" }, { "expected_node_id", nodeId }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || !Equals(OutStr(output, "exists"), "1") || !Equals(OutStr(output, "received_bytes"), c1.Length.ToString()) || !Equals(OutStr(output, "node_id"), nodeId))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 target_dir probe failed");
                        return 145;
                    }

                    // Upload chunk 2 (final) with preserved mtime
                    long targetMtime = 1700000000L;
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", targetDirUplPath }, { "upload_id", v14Uid },
                        { "staging_mode", "target_dir" }, { "offset", (long)c1.Length }, { "is_last", "1" },
                        { "chunk", c2 }, { "chunk_len", c2.Length }, { "chunk_md5", c2Md5 },
                        { "expected_node_id", nodeId }, { "mtime", targetMtime }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || !Equals(OutStr(output, "finished"), "1") || !Equals(OutStr(output, "node_id"), nodeId))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 target_dir final commit failed: " + OutStr(output, "error_message"));
                        return 146;
                    }
                    if (!Equals(OutStr(output, "mtime"), targetMtime.ToString()) || File.Exists(targetDirPartPath))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 mtime or cleanup mismatch: mtime=" + OutStr(output, "mtime"));
                        return 147;
                    }
                    long actualDiskMtime = new DateTimeOffset(File.GetLastWriteTimeUtc(targetDirUplPath)).ToUnixTimeSeconds();
                    if (actualDiskMtime != targetMtime || File.ReadAllText(targetDirUplPath, Encoding.UTF8) != "hello-chunk-1-world-chunk-2")
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 disk mtime/content mismatch: " + actualDiskMtime);
                        return 148;
                    }

                    // Verify download returns chunk_len and chunk_md5 when with_chunk_md5=1
                    byte[] fullBytes = Encoding.UTF8.GetBytes("hello-chunk-1-world-chunk-2");
                    string expectedFullMd5 = Convert.ToHexString(MD5.HashData(fullBytes)).ToLowerInvariant();
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "download" }, { "path", targetDirUplPath }, { "offset", 0L },
                        { "chunk_size", 1024 }, { "with_chunk_md5", "1" }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1")
                        || !Equals(OutStr(output, "chunk_len"), fullBytes.Length.ToString())
                        || !Equals(OutStr(output, "chunk_md5"), expectedFullMd5))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 download chunk_len/chunk_md5 mismatch: len=" + OutStr(output, "chunk_len") + " md5=" + OutStr(output, "chunk_md5"));
                        return 149;
                    }

                    // Verify in_place and custom_dir staging modes
                    string inPlacePath = Path.Combine(root, "v14_inplace_" + v14Tag + ".bin");
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", inPlacePath }, { "upload_id", "ip_" + v14Tag },
                        { "staging_mode", "in_place" }, { "offset", 0L }, { "is_last", "0" },
                        { "chunk", c1 }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || !File.Exists(inPlacePath))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 in_place chunk1 failed");
                        return 150;
                    }
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", inPlacePath }, { "upload_id", "ip_" + v14Tag },
                        { "staging_mode", "in_place" }, { "offset", (long)c1.Length }, { "is_last", "1" },
                        { "chunk", c2 }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || File.ReadAllText(inPlacePath, Encoding.UTF8) != "hello-chunk-1-world-chunk-2")
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 in_place commit failed");
                        return 151;
                    }

                    string customStageDir = Path.Combine(root, "stage_" + v14Tag);
                    string customDstPath = Path.Combine(root, "v14_custom_" + v14Tag + ".bin");
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "upload" }, { "path", customDstPath }, { "upload_id", "cd_" + v14Tag },
                        { "staging_mode", "custom_dir" }, { "staging_dir", Path.Combine(root, "..", "escape") },
                        { "offset", 0L }, { "is_last", "1" }, { "chunk", c1 }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "invalid_argument"))
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 custom_dir traversal expected invalid_argument");
                        return 152;
                    }
                    argsMap["staging_dir"] = customStageDir;
                    argsMap["create_parents"] = "1";
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(OutStr(output, "ok"), "1") || File.ReadAllText(customDstPath, Encoding.UTF8) != "hello-chunk-1-")
                    {
                        Console.Error.WriteLine("fs.manager v1.4.0 custom_dir commit failed: " + OutStr(output, "error_message"));
                        return 153;
                    }
                }
                else if (path.IndexOf("Recon", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap = new Dictionary<string, object> { { "a", "bogus_action" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 70;
                    if (!Equals(output["ok"], "0") || !Equals(output["error_code"], "invalid_action")) return 71;
                    UdpClient tmpUdp = new UdpClient(new IPEndPoint(IPAddress.Loopback, 0));
                    int closedUdpPort = ((IPEndPoint)tmpUdp.Client.LocalEndPoint).Port;
                    tmpUdp.Close();
                    argsMap = new Dictionary<string, object>
                    {
                        { "a", "udp_probe" }, { "h", "127.0.0.1" }, { "p", closedUdpPort },
                        { "ph", "00ff" }, { "t", 200 }, { "m", 256 }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 72;
                    object reconResultObj = output.ContainsKey("result") ? output["result"] : null;
                    string reconJson = reconResultObj as string ?? (reconResultObj is byte[] reconResultBytes ? Encoding.UTF8.GetString(reconResultBytes) : "");
                    if (!Equals(output["ok"], "1") || reconJson.IndexOf("\"action\":\"udp_probe\"", StringComparison.Ordinal) < 0 || reconJson.IndexOf("\"sent_bytes\":2", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("net.recon udp_probe mismatch: " + reconJson);
                        return 73;
                    }
                    try { VerifyNetFixtureRecon(plugin); }
                    catch (Exception ex) { Console.Error.WriteLine("net.recon fixture failed: " + ex.Message); return 74; }
                }
                else if (path.IndexOf("PortScan", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    TcpListener openSrv = new TcpListener(IPAddress.Loopback, 0);
                    openSrv.Start();
                    int openPort = ((IPEndPoint)openSrv.LocalEndpoint).Port;
                    TcpListener tmpSrv = new TcpListener(IPAddress.Loopback, 0);
                    tmpSrv.Start();
                    int closedPort = ((IPEndPoint)tmpSrv.LocalEndpoint).Port;
                    tmpSrv.Stop();
                    try
                    {
                        byte[] packed = new byte[] {
                            (byte)((openPort >> 8) & 0xff), (byte)(openPort & 0xff),
                            (byte)((closedPort >> 8) & 0xff), (byte)(closedPort & 0xff)
                        };
                        argsMap = new Dictionary<string, object> { { "ip", "127.0.0.1" }, { "p", packed }, { "t", 500 }, { "c", 8 } };
                        output = new Dictionary<string, object>();
                        if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 10;
                        if (!Equals(output["ok"], "1") || !Equals(output["b"], "socket") || !Equals(output["n"], "2")) return 11;
                        byte[] openBytes = output["o"] as byte[];
                        if (openBytes == null || openBytes.Length != 2 || ((openBytes[0] << 8) | openBytes[1]) != openPort) return 12;
                    }
                    finally { openSrv.Stop(); }
                    try { VerifyNetFixturePortScan(plugin); }
                    catch (Exception ex) { Console.Error.WriteLine("net.port_scan fixture failed: " + ex.Message); return 90; }
                }
                else if (path.IndexOf("DiagSysInfo", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap = new Dictionary<string, object> { { "scope", "basic" }, { "include_env", false } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 13;
                    string snap = output["data"] as string ?? (output["data"] is byte[] db ? Encoding.UTF8.GetString(db) : null);
                    if (string.IsNullOrEmpty(snap) || snap.IndexOf("\"language\":\"dotnet\"", StringComparison.Ordinal) < 0) return 14;
                }
                else if (path.IndexOf("ProcNet", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap = new Dictionary<string, object> { { "m", "proc" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 15;
                    if (!Equals(output["ok"], "1") || !output.ContainsKey("p")) return 16;
                }
                else if (path.IndexOf("HttpRepeater", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    TcpListener httpSrv = new TcpListener(IPAddress.Loopback, 0);
                    httpSrv.Start();
                    int httpPort = ((IPEndPoint)httpSrv.LocalEndpoint).Port;
                    System.Threading.Tasks.Task srvTask = System.Threading.Tasks.Task.Run(() =>
                    {
                        using TcpClient cli = httpSrv.AcceptTcpClient();
                        using NetworkStream ns = cli.GetStream();
                        using StreamReader sr = new StreamReader(ns, Encoding.ASCII, false, 4096, true);
                        string reqLine = sr.ReadLine() ?? "";
                        string method = reqLine.Split(' ')[0];
                        int cl = 0;
                        string ln;
                        while (!string.IsNullOrEmpty(ln = sr.ReadLine()))
                        {
                            if (ln.StartsWith("Content-Length:", StringComparison.OrdinalIgnoreCase))
                                int.TryParse(ln.Substring(15).Trim(), out cl);
                        }
                        char[] cbuf = new char[cl];
                        int off = 0;
                        while (off < cl)
                        {
                            int r = sr.Read(cbuf, off, cl - off);
                            if (r <= 0) break;
                            off += r;
                        }
                        string respBody = "{\"method\":\"" + method + "\",\"echo\":" + new string(cbuf, 0, off) + "}";
                        byte[] rbBytes = Encoding.UTF8.GetBytes(respBody);
                        string hdr = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nX-Echo-Method: " + method + "\r\nContent-Length: " + rbBytes.Length + "\r\nConnection: close\r\n\r\n";
                        byte[] hdrBytes = Encoding.ASCII.GetBytes(hdr);
                        ns.Write(hdrBytes, 0, hdrBytes.Length);
                        ns.Write(rbBytes, 0, rbBytes.Length);
                        ns.Flush();
                    });
                    try
                    {
                        argsMap = new Dictionary<string, object>
                        {
                            { "m", "PATCH" },
                            { "u", "http://127.0.0.1:" + httpPort + "/api/echo?ok=1" },
                            { "h", "Content-Type: application/json\r\nX-Test: dotnet\r\n" },
                            { "b", Encoding.UTF8.GetBytes("{\"msg\":\"hello-dotnet\"}") },
                            { "t", 5000 }
                        };
                        output = new Dictionary<string, object>();
                        if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 17;
                        if (!Equals(output["ok"], "1") || !Equals(output["sc"], "200")) return 18;
                        string rh = output["rh"] as string ?? "";
                        byte[] rb = output["rb"] as byte[] ?? Array.Empty<byte>();
                        string rbStr = Encoding.UTF8.GetString(rb);
                        if (rh.IndexOf("X-Echo-Method: PATCH", StringComparison.OrdinalIgnoreCase) < 0 || rbStr.IndexOf("hello-dotnet", StringComparison.Ordinal) < 0)
                        {
                            Console.Error.WriteLine("http_repeater mismatch: rh=" + rh + " rb=" + rbStr);
                            return 19;
                        }

                        // Invalid header name must fail with invalid_header instead of being silently dropped.
                        Dictionary<string, object> badHdrArgs = new Dictionary<string, object>
                        {
                            { "m", "GET" },
                            { "u", "http://127.0.0.1:" + httpPort + "/api/echo" },
                            { "h", "Bad Header: value\r\n" },
                            { "t", 5000 }
                        };
                        Dictionary<string, object> badHdrOut = new Dictionary<string, object>();
                        if (!plugin.Equals(new object[] { "exec", badHdrArgs, badHdrOut })) return 20;
                        if (!Equals(badHdrOut["ok"], "0") || !Equals(badHdrOut["error_code"], "invalid_header"))
                        {
                            Console.Error.WriteLine("http_repeater expected invalid_header for malformed header, got ok=" + (badHdrOut.ContainsKey("ok") ? badHdrOut["ok"] : "null") + " code=" + (badHdrOut.ContainsKey("error_code") ? badHdrOut["error_code"] : "null"));
                            return 21;
                        }
                    }
                    finally
                    {
                        httpSrv.Stop();
                        srvTask.Wait(2000);
                    }
                }
                else if (path.IndexOf("DbManager", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap = new Dictionary<string, object> { { "a", "hello" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 22;
                    if (!Equals(output["ok"], "1")) { Console.Error.WriteLine("db.manager hello failed"); return 23; }
                    string helloJson = DecodeDbPayload(output);
                    if (helloJson.IndexOf("\"kind\":\"hello\"", StringComparison.Ordinal) < 0 || helloJson.IndexOf("\"language\":\"dotnet\"", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("db.manager hello mismatch: " + helloJson);
                        return 24;
                    }

                    var fakeLibs = new List<object>();
                    for (int li = 0; li < 6; li++) fakeLibs.Add("/nonexistent/noone-interop-dotnet-provider-padding-" + li + ".dll");
                    argsMap = new Dictionary<string, object> { { "a", "drivers" }, { "libs", fakeLibs } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 25;
                    if (!Equals(output["ok"], "1") || !Equals(output["z"], "g"))
                    {
                        Console.Error.WriteLine("db.manager drivers expected ok=1 and z=g");
                        return 26;
                    }
                    string driversJson = DecodeDbPayload(output);
                    if (driversJson.IndexOf("\"kind\":\"drivers\"", StringComparison.Ordinal) < 0 || driversJson.IndexOf("noone-interop-dotnet-provider-padding-0.dll", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("db.manager drivers mismatch: " + driversJson);
                        return 27;
                    }

                    argsMap = new Dictionary<string, object> { { "a", "unknown_action" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 28;
                    if (!Equals(output["ok"], "0") || !Equals(output["error_code"], "invalid_argument"))
                    {
                        Console.Error.WriteLine("db.manager unknown action mismatch");
                        return 29;
                    }

                    argsMap = new Dictionary<string, object>
                    {
                        { "a", "test" },
                        { "c", new Dictionary<string, object> { { "engine", "postgresql" }, { "connstr", "Host=127.0.0.1;Database=test" } } }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 30;
                    if (!Equals(output["ok"], "0") || !Equals(output["error_code"], "provider_missing"))
                    {
                        Console.Error.WriteLine("db.manager missing provider expected provider_missing, got " + (output.ContainsKey("error_code") ? output["error_code"] : "null"));
                        return 31;
                    }

                    argsMap = new Dictionary<string, object> { { "a", "close" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !Equals(output["ok"], "1")) return 32;
                    if (!plugin.Equals(new object[] { "close" })) return 33;
                }
                else if (path.IndexOf("DbInspector", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    string envPath = Path.Combine(root, ".env");
                    File.WriteAllText(envPath, "DATABASE_URL=postgres://interop_user:interopPlainPass!@127.0.0.1:5432/interop_db\n");
                    argsMap = new Dictionary<string, object>
                    {
                        { "a", "inspect" },
                        { "roots", new List<object> { root } }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 34;
                    string okStr = output.ContainsKey("ok") ? Convert.ToString(output["ok"]) : "";
                    if (okStr != "1" && !string.Equals(okStr, "true", StringComparison.OrdinalIgnoreCase))
                    {
                        Console.Error.WriteLine("db.inspector inspect failed");
                        return 35;
                    }
                    string inspJson = DecodeDbPayload(output);
                    if (inspJson.IndexOf("\"kind\":\"site_db_inspection\"", StringComparison.Ordinal) < 0 ||
                        inspJson.IndexOf("\"language\":\"dotnet\"", StringComparison.Ordinal) < 0 ||
                        inspJson.IndexOf("interopPlainPass!", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("db.inspector payload mismatch: " + inspJson);
                        return 36;
                    }
                }
                else if (path.IndexOf("ArchivePack", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    string subDir = Path.Combine(root, "pack_dir");
                    Directory.CreateDirectory(subDir);
                    File.WriteAllText(Path.Combine(subDir, "alpha.txt"), "dotnet-archive-alpha");
                    string zipPath = Path.Combine(root, "bundle_" + Path.GetFileNameWithoutExtension(path) + ".zip");
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "compress" },
                        { "paths", subDir },
                        { "output", zipPath },
                        { "format", "zip" },
                        { "level", "6" },
                        { "overwrite", "0" },
                        { "include_root", "1" },
                        { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 37;
                    if (!Equals(output["ok"], "1") || !File.Exists(zipPath))
                    {
                        Console.Error.WriteLine("archive.pack compress failed: " + (output.ContainsKey("error_message") ? output["error_message"] : "no_error"));
                        return 38;
                    }
                    byte[] zipRaw = File.ReadAllBytes(zipPath);
                    if (zipRaw.Length < 22 || zipRaw[0] != 0x50 || zipRaw[1] != 0x4B || zipRaw[2] != 0x03 || zipRaw[3] != 0x04)
                    {
                        Console.Error.WriteLine("archive.pack output is not a valid PKZIP archive");
                        return 39;
                    }
                    string shaStr = output.ContainsKey("sha256") ? Convert.ToString(output["sha256"]) : "";
                    if (shaStr.Length != 64 || !Equals(output["files"], "1"))
                    {
                        Console.Error.WriteLine("archive.pack metadata mismatch: sha256=" + shaStr + " files=" + (output.ContainsKey("files") ? output["files"] : "null"));
                        return 40;
                    }
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 41;
                    if (!Equals(output["ok"], "0") || !Equals(output["error_code"], "output_exists"))
                    {
                        Console.Error.WriteLine("archive.pack overwrite=0 expected output_exists");
                        return 42;
                    }

                    // Verify archive.pack list, extract, overwrite guard, allowed_roots, and 5 malicious ZIP rejections
                    var listArgs = new Dictionary<string, object> { { "action", "list" }, { "archive", zipPath }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", listArgs, output }) || !Equals(output["ok"], "1") || !Equals(output["safe"], "1") || !Equals(output["files"], "1"))
                    {
                        Console.Error.WriteLine("archive.pack list failed");
                        return 52;
                    }
                    string extractOut = Path.Combine(root, "extract_" + Path.GetFileNameWithoutExtension(path));
                    var extractArgs = new Dictionary<string, object> { { "action", "extract" }, { "archive", zipPath }, { "output", extractOut }, { "overwrite", "0" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", extractArgs, output }) || !Equals(output["ok"], "1") || !Equals(output["files"], "1"))
                    {
                        Console.Error.WriteLine("archive.pack extract failed: " + (output.ContainsKey("error_message") ? output["error_message"] : "no_err"));
                        return 53;
                    }
                    if (File.ReadAllText(Path.Combine(extractOut, "pack_dir", "alpha.txt")) != "dotnet-archive-alpha") return 54;
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", extractArgs, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "already_exists")) return 55;
                    extractArgs["overwrite"] = "1";
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", extractArgs, output }) || !Equals(output["ok"], "1")) return 56;

                    var outsideList = new Dictionary<string, object> { { "action", "list" }, { "archive", "/noone-outside-dotnet/denied.zip" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", outsideList, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "permission_denied")) return 57;

                    var outsideExtract = new Dictionary<string, object> { { "action", "extract" }, { "archive", zipPath }, { "output", "/noone-outside-dotnet/out" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", outsideExtract, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "permission_denied")) return 58;

                    var malCases = new List<KeyValuePair<string, List<Tuple<string, string, int>>>>
                    {
                        new KeyValuePair<string, List<Tuple<string, string, int>>>("abs", new List<Tuple<string, string, int>> { Tuple.Create("/etc/pwn.txt", "x", 0x81A4) }),
                        new KeyValuePair<string, List<Tuple<string, string, int>>>("trav", new List<Tuple<string, string, int>> { Tuple.Create("../escape.txt", "x", 0x81A4) }),
                        new KeyValuePair<string, List<Tuple<string, string, int>>>("sym", new List<Tuple<string, string, int>> { Tuple.Create("evil_link", "../../etc/passwd", 0xA1FF) }),
                        new KeyValuePair<string, List<Tuple<string, string, int>>>("ctrl", new List<Tuple<string, string, int>> { Tuple.Create("bad\x07name.txt", "x", 0x81A4) }),
                        new KeyValuePair<string, List<Tuple<string, string, int>>>("case", new List<Tuple<string, string, int>> { Tuple.Create("ReadMe.txt", "a", 0x81A4), Tuple.Create("readme.txt", "b", 0x81A4) }),
                    };
                    foreach (var mc in malCases)
                    {
                        string malZip = Path.Combine(root, "mal_" + Path.GetFileNameWithoutExtension(path) + "_" + mc.Key + ".zip");
                        File.WriteAllBytes(malZip, BuildRawZip(mc.Value));
                        output = new Dictionary<string, object>();
                        var ml = new Dictionary<string, object> { { "action", "list" }, { "archive", malZip }, { "allowed_roots", root } };
                        if (!plugin.Equals(new object[] { "exec", ml, output }) || !Equals(output["ok"], "1") || !Equals(output["safe"], "0"))
                        {
                            Console.Error.WriteLine("archive.pack mal list expected safe=0 for " + mc.Key);
                            return 59;
                        }
                        string malOut = Path.Combine(root, "mal_out_" + Path.GetFileNameWithoutExtension(path) + "_" + mc.Key);
                        output = new Dictionary<string, object>();
                        var me = new Dictionary<string, object> { { "action", "extract" }, { "archive", malZip }, { "output", malOut }, { "overwrite", "1" }, { "allowed_roots", root } };
                        if (!plugin.Equals(new object[] { "exec", me, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "unsafe_archive_entry"))
                        {
                            Console.Error.WriteLine("archive.pack mal extract expected unsafe_archive_entry for " + mc.Key);
                            return 60;
                        }
                        if (Directory.Exists(malOut) && Directory.GetFileSystemEntries(malOut).Length > 0)
                        {
                            Console.Error.WriteLine("archive.pack mal extract wrote files for " + mc.Key);
                            return 61;
                        }
                    }

                    // ZipCrypto round-trip (UTF-8 password), password_required / invalid_password, encrypted symlink list, and Bit-3 Data Descriptor
                    string encPw = "p@ss-密码-dotnet";
                    string encZip = Path.Combine(root, "enc_" + Path.GetFileNameWithoutExtension(path) + ".zip");
                    output = new Dictionary<string, object>();
                    var encPack = new Dictionary<string, object> { { "action", "compress" }, { "paths", subDir }, { "output", encZip }, { "level", "6" }, { "overwrite", "1" }, { "password", encPw }, { "allowed_roots", root } };
                    if (!plugin.Equals(new object[] { "exec", encPack, output }) || !Equals(output["ok"], "1") || !Equals(output["encrypted"], "1"))
                    {
                        Console.Error.WriteLine("archive.pack encrypted compress failed");
                        return 62;
                    }
                    output = new Dictionary<string, object>();
                    var encList = new Dictionary<string, object> { { "action", "list" }, { "archive", encZip }, { "allowed_roots", root } };
                    if (!plugin.Equals(new object[] { "exec", encList, output }) || !Equals(output["ok"], "1") || (output["entries_json"] as string ?? "").IndexOf("\"encrypted\":true", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("archive.pack encrypted list missing encrypted flag");
                        return 63;
                    }
                    string encOut = Path.Combine(root, "enc_out_" + Path.GetFileNameWithoutExtension(path));
                    output = new Dictionary<string, object>();
                    var encExt = new Dictionary<string, object> { { "action", "extract" }, { "archive", encZip }, { "output", encOut }, { "overwrite", "1" }, { "allowed_roots", root } };
                    if (!plugin.Equals(new object[] { "exec", encExt, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "password_required"))
                    {
                        Console.Error.WriteLine("archive.pack encrypted extract expected password_required");
                        return 64;
                    }
                    encExt["password"] = "wrong-pw";
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", encExt, output }) || !Equals(output["ok"], "0") || !Equals(output["error_code"], "invalid_password"))
                    {
                        Console.Error.WriteLine("archive.pack encrypted extract expected invalid_password");
                        return 65;
                    }
                    encExt["password"] = encPw;
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", encExt, output }) || !Equals(output["ok"], "1") || File.ReadAllText(Path.Combine(encOut, "pack_dir", "alpha.txt"), Encoding.UTF8) != "dotnet-archive-alpha")
                    {
                        Console.Error.WriteLine("archive.pack encrypted extract failed: " + (output.ContainsKey("error_message") ? output["error_message"] : "content_mismatch"));
                        return 66;
                    }
                    string encSymZip = Path.Combine(root, "enc_sym_" + Path.GetFileNameWithoutExtension(path) + ".zip");
                    File.WriteAllBytes(encSymZip, BuildEncryptedRawZip("enc_link", "target.txt", 0xA1FF, "sym-pw", false));
                    output = new Dictionary<string, object>();
                    var esList = new Dictionary<string, object> { { "action", "list" }, { "archive", encSymZip }, { "allowed_roots", root } };
                    if (!plugin.Equals(new object[] { "exec", esList, output }) || !Equals(output["ok"], "1") || !Equals(output["safe"], "0") || (output["entries_json"] as string ?? "").IndexOf("encrypted_symlink", StringComparison.Ordinal) < 0)
                    {
                        Console.Error.WriteLine("archive.pack encrypted symlink list failed");
                        return 67;
                    }
                    string bit3Zip = Path.Combine(root, "enc_bit3_" + Path.GetFileNameWithoutExtension(path) + ".zip");
                    string bit3Out = Path.Combine(root, "enc_bit3_out_" + Path.GetFileNameWithoutExtension(path));
                    File.WriteAllBytes(bit3Zip, BuildEncryptedRawZip("bit3.txt", "bit3-data-descriptor-payload", 0x81A4, encPw, true));
                    output = new Dictionary<string, object>();
                    var b3Ext = new Dictionary<string, object> { { "action", "extract" }, { "archive", bit3Zip }, { "output", bit3Out }, { "overwrite", "1" }, { "password", encPw }, { "allowed_roots", root } };
                    if (!plugin.Equals(new object[] { "exec", b3Ext, output }) || !Equals(output["ok"], "1") || File.ReadAllText(Path.Combine(bit3Out, "bit3.txt"), Encoding.UTF8) != "bit3-data-descriptor-payload")
                    {
                        Console.Error.WriteLine("archive.pack bit3 extract failed: " + (output.ContainsKey("error_message") ? output["error_message"] : "content_mismatch"));
                        return 68;
                    }
                    if (!plugin.Equals(new object[] { "close" })) return 43;
                }
                else if (path.IndexOf("DesktopScreenshot", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    argsMap = new Dictionary<string, object> { { "action", "probe" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 100;
                    if (!Equals(OutStr(output, "ok"), "1") || !Equals(OutStr(output, "action"), "probe") || !Equals(OutStr(output, "runtime"), "dotnet"))
                    {
                        Console.Error.WriteLine("desktop.screenshot probe metadata mismatch");
                        return 101;
                    }
                    bool desktopSupported = Equals(OutStr(output, "supported"), "1");
                    bool windowsHost = Path.DirectorySeparatorChar == '\\';
                    if (!windowsHost && (desktopSupported || !Equals(OutStr(output, "reason_code"), "unsupported_platform")))
                    {
                        Console.Error.WriteLine("desktop.screenshot non-Windows probe expected unsupported_platform");
                        return 102;
                    }
                    if (!desktopSupported && OutStr(output, "reason_code").Length == 0)
                    {
                        Console.Error.WriteLine("desktop.screenshot unavailable probe omitted reason_code");
                        return 103;
                    }

                    argsMap = new Dictionary<string, object> { { "action", "invalid" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 104;
                    if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "invalid_input"))
                    {
                        Console.Error.WriteLine("desktop.screenshot invalid action mismatch");
                        return 105;
                    }

                    argsMap = new Dictionary<string, object> { { "action", "capture" }, { "allowed_roots", root } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 106;
                    if (!Equals(OutStr(output, "ok"), "0")
                        || !Equals(OutStr(output, "error_code"), "permission_denied")
                        || !Equals(OutStr(output, "reason_code"), "path_required_for_allowed_roots"))
                    {
                        Console.Error.WriteLine("desktop.screenshot missing output_path expected permission_denied");
                        return 107;
                    }

                    argsMap = new Dictionary<string, object> { { "action", "capture" }, { "overwrite", "not-a-boolean" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 108;
                    if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "invalid_input"))
                    {
                        Console.Error.WriteLine("desktop.screenshot invalid overwrite expected invalid_input");
                        return 109;
                    }

                    argsMap = new Dictionary<string, object> { { "action", "capture" }, { "max_inline_bytes", "0" } };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 114;
                    if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "invalid_input"))
                    {
                        Console.Error.WriteLine("desktop.screenshot max_inline_bytes=0 expected invalid_input");
                        return 115;
                    }

                    string outsidePath = Path.Combine(Path.GetTempPath(), "desktop-screenshot-outside-" + Guid.NewGuid().ToString("N") + ".png");
                    argsMap = new Dictionary<string, object>
                    {
                        { "action", "capture" }, { "output_path", outsidePath }, { "allowed_roots", root }
                    };
                    output = new Dictionary<string, object>();
                    if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 116;
                    if (!Equals(OutStr(output, "ok"), "0")
                        || !Equals(OutStr(output, "error_code"), "permission_denied")
                        || !Equals(OutStr(output, "reason_code"), "path_outside_allowed_roots"))
                    {
                        Console.Error.WriteLine("desktop.screenshot outside allowed_roots expected permission_denied");
                        return 117;
                    }

                    if (windowsHost)
                    {
                        string tag = Guid.NewGuid().ToString("N");
                        string victimFile = Path.Combine(root, "desktop-victim-" + tag + ".png");
                        string fileLink = Path.Combine(root, "desktop-file-link-" + tag + ".png");
                        string realDir = Path.Combine(root, "desktop-real-dir-" + tag);
                        string dirLink = Path.Combine(root, "desktop-dir-link-" + tag);
                        string rootLink = Path.Combine(root, "desktop-root-link-" + tag);
                        string dirJunction = Path.Combine(root, "desktop-dir-junction-" + tag);
                        string rootJunction = Path.Combine(root, "desktop-root-junction-" + tag);
                        File.WriteAllBytes(victimFile, new byte[] { 1, 2, 3 });
                        Directory.CreateDirectory(realDir);
                        try
                        {
                            bool dirJunctionCreated = CreateWindowsJunction(dirJunction, realDir);
                            if (!dirJunctionCreated)
                            {
                                Console.Error.WriteLine("desktop.screenshot failed to create NTFS junction for directory assertion");
                                return 124;
                            }
                            argsMap = new Dictionary<string, object>
                            {
                                { "action", "capture" }, { "output_path", Path.Combine(dirJunction, "shot.png") },
                                { "allowed_roots", root }
                            };
                            output = new Dictionary<string, object>();
                            if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 125;
                            if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "permission_denied"))
                            {
                                Console.Error.WriteLine("desktop.screenshot NTFS junction parent expected permission_denied");
                                return 126;
                            }

                            bool rootJunctionCreated = CreateWindowsJunction(rootJunction, root);
                            if (!rootJunctionCreated)
                            {
                                Console.Error.WriteLine("desktop.screenshot failed to create NTFS junction for allowed_roots assertion");
                                return 127;
                            }
                            argsMap = new Dictionary<string, object>
                            {
                                { "action", "capture" }, { "output_path", Path.Combine(root, "desktop-junction-root-shot-" + tag + ".png") },
                                { "allowed_roots", rootJunction }
                            };
                            output = new Dictionary<string, object>();
                            if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 128;
                            if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "permission_denied"))
                            {
                                Console.Error.WriteLine("desktop.screenshot NTFS junction allowed_root expected permission_denied");
                                return 129;
                            }

                            bool fileLinkCreated = false;
                            try
                            {
                                File.CreateSymbolicLink(fileLink, victimFile);
                                fileLinkCreated = true;
                            }
                            catch (Exception ex)
                            {
                                Console.Error.WriteLine("Skipped desktop.screenshot file reparse assertion: " + ex.Message);
                            }
                            if (fileLinkCreated)
                            {
                                argsMap = new Dictionary<string, object>
                                {
                                    { "action", "capture" }, { "output_path", fileLink },
                                    { "overwrite", "1" }, { "allowed_roots", root }
                                };
                                output = new Dictionary<string, object>();
                                if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 118;
                                if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "permission_denied"))
                                {
                                    Console.Error.WriteLine("desktop.screenshot file reparse point expected permission_denied");
                                    return 119;
                                }
                            }

                            bool dirLinkCreated = false;
                            try
                            {
                                Directory.CreateSymbolicLink(dirLink, realDir);
                                dirLinkCreated = true;
                            }
                            catch (Exception ex)
                            {
                                Console.Error.WriteLine("Skipped desktop.screenshot directory reparse assertion: " + ex.Message);
                            }
                            if (dirLinkCreated)
                            {
                                argsMap = new Dictionary<string, object>
                                {
                                    { "action", "capture" }, { "output_path", Path.Combine(dirLink, "shot.png") },
                                    { "allowed_roots", root }
                                };
                                output = new Dictionary<string, object>();
                                if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 120;
                                if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "permission_denied"))
                                {
                                    Console.Error.WriteLine("desktop.screenshot directory reparse point expected permission_denied");
                                    return 121;
                                }
                            }

                            bool rootLinkCreated = false;
                            try
                            {
                                Directory.CreateSymbolicLink(rootLink, root);
                                rootLinkCreated = true;
                            }
                            catch (Exception ex)
                            {
                                Console.Error.WriteLine("Skipped desktop.screenshot allowed root reparse assertion: " + ex.Message);
                            }
                            if (rootLinkCreated)
                            {
                                argsMap = new Dictionary<string, object>
                                {
                                    { "action", "capture" }, { "output_path", Path.Combine(root, "desktop-root-shot-" + tag + ".png") },
                                    { "allowed_roots", rootLink }
                                };
                                output = new Dictionary<string, object>();
                                if (!plugin.Equals(new object[] { "exec", argsMap, output })) return 122;
                                if (!Equals(OutStr(output, "ok"), "0") || !Equals(OutStr(output, "error_code"), "permission_denied"))
                                {
                                    Console.Error.WriteLine("desktop.screenshot allowed root reparse point expected permission_denied");
                                    return 123;
                                }
                            }
                        }
                        finally
                        {
                            try { File.Delete(fileLink); } catch { }
                            try { Directory.Delete(dirLink); } catch { }
                            try { Directory.Delete(rootLink); } catch { }
                            try { Directory.Delete(dirJunction); } catch { }
                            try { Directory.Delete(rootJunction); } catch { }
                        }
                    }

                    if (desktopSupported)
                    {
                        string capturePath = Path.Combine(root, "desktop_" + Path.GetFileNameWithoutExtension(path) + ".png");
                        argsMap = new Dictionary<string, object>
                        {
                            { "action", "capture" }, { "target", "primary" }, { "output_path", capturePath },
                            { "overwrite", "1" }, { "inline", "1" }, { "allowed_roots", root }
                        };
                        output = new Dictionary<string, object>();
                        if (!plugin.Equals(new object[] { "exec", argsMap, output }))
                        {
                            Console.Error.WriteLine("desktop.screenshot capture failed: " + OutStr(output, "error_code") + " " + OutStr(output, "error_message"));
                            return 110;
                        }
                        if (!Equals(OutStr(output, "ok"), "1") || !File.Exists(capturePath))
                        {
                            Console.Error.WriteLine("desktop.screenshot capture did not produce file");
                            return 111;
                        }
                        byte[] png = File.ReadAllBytes(capturePath);
                        if (png.Length < 8 || png[0] != 0x89 || png[1] != 0x50 || png[2] != 0x4E || png[3] != 0x47)
                        {
                            Console.Error.WriteLine("desktop.screenshot capture file is not PNG");
                            return 112;
                        }
                        if (OutStr(output, "sha256").Length != 64 || OutStr(output, "mime_type") != "image/png")
                        {
                            Console.Error.WriteLine("desktop.screenshot capture metadata mismatch");
                            return 113;
                        }
                    }
                }
                else if (path.IndexOf("DotNetConfigAudit", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    int auditRc = VerifyDotNetConfigAudit(plugin, root, Path.GetFileNameWithoutExtension(path));
                    if (auditRc != 0) return auditRc;
                }
                else
                {
                    argsMap = new Dictionary<string, object> { { "cmd", "printf nested-dotnet" }, { "cwd", root }, { "timeout_ms", 5000 } };
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !(output["exit_code"] is long) || !(output["truncated"] is bool)) return 6;
                    byte[] cmdStdoutBytes = output["stdout"] as byte[];
                    string cmdStdout = cmdStdoutBytes != null ? Encoding.UTF8.GetString(cmdStdoutBytes) : (output["stdout"] as string ?? "");
                    if (cmdStdoutBytes == null || cmdStdout.Trim() != "nested-dotnet") { Console.Error.WriteLine("cmd output: " + cmdStdout + " error: " + output["stderr"] + " code: " + output["exit_code"]); return 7; }
                    argsMap = new Dictionary<string, object> { { "cmd", "printf stream-out; printf stream-err >&2; exit 7" }, { "cwd", root }, { "timeout_ms", 5000 } };
                    var sink = new Sink();
                    if (!plugin.Equals(new object[] { "stream", "cmd.exec", argsMap, sink })) return 8;
                    if (sink.Stdout.ToString().Trim() != "stream-out" || sink.Stderr.ToString().Trim() != "stream-err" || sink.ExitCode != 7)
                    {
                        Console.Error.WriteLine("cmd stream result was truncated: stdout=" + sink.Stdout + " stderr=" + sink.Stderr + " exit=" + sink.ExitCode);
                        return 9;
                    }
                }
            }
            Console.WriteLine("Verified fs.manager, cmd.exec, net.port_scan, net.recon, diag.sys_info, sys.proc_net, net.http_repeater, db.manager and db.inspector nested NTLV ABI and stream entry");
            return 0;
        }
        finally { Directory.Delete(root, true); }
    }

    private sealed class NetFixture
    {
        private readonly Dictionary<string, JsonElement> values = new Dictionary<string, JsonElement>();
        public string Host;

        public static NetFixture Load()
        {
            string path = "";
            foreach (object keyObj in Environment.GetEnvironmentVariables().Keys)
            {
                string key = Convert.ToString(keyObj);
                if (key.EndsWith("_NET_FIXTURE_CONFIG", StringComparison.Ordinal))
                {
                    string val = Environment.GetEnvironmentVariable(key);
                    if (!string.IsNullOrEmpty(val)) { path = val; break; }
                }
            }
            if (string.IsNullOrEmpty(path) || !File.Exists(path)) return null;
            NetFixture f = new NetFixture();
            using (JsonDocument doc = JsonDocument.Parse(File.ReadAllText(path)))
            {
                foreach (JsonProperty prop in doc.RootElement.EnumerateObject())
                {
                    f.values[prop.Name] = prop.Value.Clone();
                }
            }
            f.Host = f.Str("host");
            return f;
        }

        public string Str(string key)
        {
            JsonElement v;
            if (!values.TryGetValue(key, out v)) throw new InvalidOperationException("fixture config missing key " + key);
            if (v.ValueKind == JsonValueKind.String) return v.GetString();
            return v.ToString();
        }

        public int Int(string key)
        {
            JsonElement v;
            if (!values.TryGetValue(key, out v)) throw new InvalidOperationException("fixture config missing key " + key);
            if (v.ValueKind == JsonValueKind.Number) return v.GetInt32();
            return int.Parse(v.ToString());
        }
    }

    private static void Require(bool cond, string message)
    {
        if (!cond) throw new InvalidOperationException(message);
    }

    private static Dictionary<string, object> ExecPlugin(object plugin, Dictionary<string, object> args, string label)
    {
        Dictionary<string, object> output = new Dictionary<string, object>();
        if (!plugin.Equals(new object[] { "exec", args, output })) throw new InvalidOperationException(label + " Map ABI rejected");
        return output;
    }

    private static string OutStr(Dictionary<string, object> output, string key)
    {
        if (!output.ContainsKey(key) || output[key] == null) return "";
        byte[] b = output[key] as byte[];
        if (b != null) return Encoding.UTF8.GetString(b);
        return Convert.ToString(output[key]);
    }

    private static bool OutHas(Dictionary<string, object> output, string key)
    {
        if (!output.ContainsKey(key) || output[key] == null) return false;
        string s = OutStr(output, key);
        return s.Length > 0;
    }

    private static byte[] OutBytes(Dictionary<string, object> output, string key)
    {
        if (!output.ContainsKey(key) || output[key] == null) return new byte[0];
        byte[] b = output[key] as byte[];
        if (b != null) return b;
        return Encoding.UTF8.GetBytes(Convert.ToString(output[key]));
    }

    private static byte[] PackPorts(params int[] ports)
    {
        byte[] packed = new byte[ports.Length * 2];
        for (int i = 0; i < ports.Length; i++)
        {
            packed[i * 2] = (byte)((ports[i] >> 8) & 0xff);
            packed[i * 2 + 1] = (byte)(ports[i] & 0xff);
        }
        return packed;
    }

    private static int[] UnpackPorts(byte[] b)
    {
        int[] ports = new int[b.Length / 2];
        for (int i = 0; i < ports.Length; i++) ports[i] = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
        return ports;
    }

    private static string HexOf(string s)
    {
        byte[] b = Encoding.UTF8.GetBytes(s);
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", System.Globalization.CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static JsonElement ParseJson(string json)
    {
        using (JsonDocument doc = JsonDocument.Parse(json)) return doc.RootElement.Clone();
    }

    private static string JStr(JsonElement obj, string key)
    {
        JsonElement v;
        if (obj.ValueKind != JsonValueKind.Object || !obj.TryGetProperty(key, out v)) return "";
        if (v.ValueKind == JsonValueKind.String) return v.GetString();
        return v.ToString();
    }

    private static int JInt(JsonElement obj, string key)
    {
        JsonElement v;
        if (!obj.TryGetProperty(key, out v)) return int.MinValue;
        if (v.ValueKind == JsonValueKind.Number) return v.GetInt32();
        return int.Parse(v.GetString());
    }

    private static bool JBool(JsonElement obj, string key)
    {
        JsonElement v;
        if (!obj.TryGetProperty(key, out v)) return false;
        return v.ValueKind == JsonValueKind.True;
    }

    private static bool HasAnswerData(JsonElement answers, string expectedSubstring)
    {
        if (answers.ValueKind != JsonValueKind.Array) return false;
        foreach (JsonElement item in answers.EnumerateArray())
        {
            if (JStr(item, "data").IndexOf(expectedSubstring, StringComparison.Ordinal) >= 0) return true;
        }
        return false;
    }

    private static void VerifyNetFixturePortScan(object plugin)
    {
        NetFixture f = NetFixture.Load();
        if (f == null) return;
        int httpPort = f.Int("http_banner_port");
        int sshPort = f.Int("ssh_banner_port");
        int mysqlPort = f.Int("mysql_banner_port");
        int redisPort = f.Int("redis_banner_port");
        int closedPort = f.Int("closed_tcp_port");
        int udpEchoPort = f.Int("udp_echo_port");
        int udpSilentPort = f.Int("udp_silent_port");
        string mysqlVersion = f.Str("mysql_version");
        int[] openPorts = new int[] { httpPort, sshPort, mysqlPort, redisPort };
        Array.Sort(openPorts);
        int[] scanPorts = new int[] { openPorts[0], openPorts[1], openPorts[2], openPorts[3], closedPort };
        Dictionary<int, string[]> expectedFp = new Dictionary<int, string[]>();
        expectedFp[httpPort] = new string[] { "http", "nginx", "1.25.0" };
        expectedFp[sshPort] = new string[] { "ssh", "OpenSSH", "9.6p1" };
        expectedFp[mysqlPort] = new string[] { "mysql", "MySQL", mysqlVersion };
        expectedFp[redisPort] = new string[] { "redis", "Redis", "7.2.4" };

        Dictionary<string, object> args = new Dictionary<string, object>
        {
            { "ip", f.Host }, { "p", PackPorts(scanPorts) }, { "t", "800" }, { "c", "16" }, { "eh", "5000" },
            { "gb", "1" }, { "fp", "1" }, { "ud", "1" }, { "bt", "1000" }, { "bb", "2048" },
            { "up", PackPorts(udpEchoPort, udpSilentPort) }, { "uh", "68656c6c6f" }, { "ut", "300" }, { "um", "4096" }
        };
        Dictionary<string, object> output = ExecPlugin(plugin, args, "net.port_scan enhanced");
        Require(Equals(OutStr(output, "ok"), "1"), "enhanced scan failed " + OutStr(output, "error_code") + ":" + OutStr(output, "error_message"));
        Require(Equals(OutStr(output, "n"), scanPorts.Length.ToString()), "enhanced checked mismatch " + OutStr(output, "n"));
        int[] actualOpen = UnpackPorts(OutBytes(output, "o"));
        Array.Sort(actualOpen);
        Require(actualOpen.Length == openPorts.Length, "enhanced open count mismatch " + actualOpen.Length);
        for (int i = 0; i < openPorts.Length; i++) Require(actualOpen[i] == openPorts[i], "enhanced open port mismatch " + string.Join(",", actualOpen));
        JsonElement banners = ParseJson(OutStr(output, "bn"));
        JsonElement fps = ParseJson(OutStr(output, "fp"));
        JsonElement udpResults = ParseJson(OutStr(output, "ur"));
        Require(banners.GetArrayLength() == 4, "enhanced banners count " + banners.GetArrayLength());
        Require(fps.GetArrayLength() == 4, "enhanced fingerprints count " + fps.GetArrayLength());
        Require(udpResults.GetArrayLength() == 2, "enhanced udp results count " + udpResults.GetArrayLength());
        int bi = 0;
        foreach (JsonElement b in banners.EnumerateArray())
        {
            int port = JInt(b, "port");
            Require(port == openPorts[bi], "banner port order mismatch " + port);
            bi++;
            string banner = JStr(b, "banner");
            string rawHex = JStr(b, "raw_hex");
            Require(banner.Length > 0, "banner text missing port " + port);
            Require(rawHex.Length > 0, "banner raw_hex missing port " + port);
            if (port == httpPort) Require(banner.IndexOf("Server: nginx/1.25.0", StringComparison.Ordinal) >= 0, "http banner mismatch " + banner);
            if (port == sshPort) Require(banner.StartsWith("SSH-2.0-OpenSSH_9.6p1", StringComparison.Ordinal), "ssh banner mismatch " + banner);
            if (port == mysqlPort) Require(rawHex.IndexOf(HexOf(mysqlVersion), StringComparison.Ordinal) >= 0, "mysql raw hex mismatch");
            if (port == redisPort) Require(banner.IndexOf("redis_version:7.2.4", StringComparison.Ordinal) >= 0, "redis banner mismatch " + banner);
        }
        foreach (JsonElement fp in fps.EnumerateArray())
        {
            int port = JInt(fp, "port");
            string[] want;
            Require(expectedFp.TryGetValue(port, out want), "unexpected fingerprint port " + port);
            Require(Equals(JStr(fp, "service"), want[0]), "fp service mismatch " + fp.ToString());
            Require(Equals(JStr(fp, "product"), want[1]), "fp product mismatch " + fp.ToString());
            Require(Equals(JStr(fp, "version"), want[2]), "fp version mismatch " + fp.ToString());
            Require(Equals(JStr(fp, "confidence"), "high"), "fp confidence mismatch " + fp.ToString());
        }
        JsonElement echoRes = default(JsonElement);
        JsonElement silentRes = default(JsonElement);
        foreach (JsonElement u in udpResults.EnumerateArray())
        {
            int port = JInt(u, "port");
            if (port == udpEchoPort) echoRes = u;
            if (port == udpSilentPort) silentRes = u;
        }
        Require(echoRes.ValueKind == JsonValueKind.Object && silentRes.ValueKind == JsonValueKind.Object, "udp result ports missing");
        Require(Equals(JStr(echoRes, "status"), "responded"), "udp echo status " + echoRes.ToString());
        Require(Equals(JStr(echoRes, "sent_hex"), "68656c6c6f"), "udp echo sent_hex " + echoRes.ToString());
        Require(Equals(JStr(echoRes, "response_hex"), "6563686f3a68656c6c6f"), "udp echo response_hex " + echoRes.ToString());
        Require(JInt(echoRes, "response_bytes") == 10, "udp echo response_bytes " + echoRes.ToString());
        Require(Equals(JStr(echoRes, "response_text"), "echo:hello"), "udp echo response_text " + echoRes.ToString());
        Require(Equals(JStr(silentRes, "status"), "no_response"), "udp silent status " + silentRes.ToString());
        Require(Equals(JStr(silentRes, "error_code"), "timeout"), "udp silent error_code " + silentRes.ToString());
        int[] respondedUdp = UnpackPorts(OutBytes(output, "u"));
        Require(respondedUdp.Length == 1 && respondedUdp[0] == udpEchoPort, "responded udp port mismatch " + string.Join(",", respondedUdp));

        output = ExecPlugin(plugin, new Dictionary<string, object>
        {
            { "ip", f.Host }, { "p", PackPorts(openPorts) }, { "t", "800" }, { "c", "8" }, { "eh", "3000" },
            { "gb", "0" }, { "fp", "1" }, { "ud", "0" }, { "bt", "800" }, { "bb", "2048" }
        }, "net.port_scan fp-only");
        Require(Equals(OutStr(output, "ok"), "1"), "fp-only failed");
        string fpOnlyBn = OutStr(output, "bn");
        Require(fpOnlyBn.Length == 0 || fpOnlyBn == "[]", "fp-only should omit banners: " + fpOnlyBn);
        Require(ParseJson(OutStr(output, "fp")).GetArrayLength() == 4, "fp-only fingerprints mismatch");

        output = ExecPlugin(plugin, new Dictionary<string, object>
        {
            { "ip", f.Host }, { "p", PackPorts(openPorts) }, { "t", "800" }, { "c", "8" }, { "eh", "3000" },
            { "gb", "true" }, { "fp", "yes" }, { "ud", "true" }
        }, "net.port_scan flags non-1");
        Require(Equals(OutStr(output, "ok"), "1"), "non-1 flags failed");
        Require(OutStr(output, "bn").Length == 0 && OutStr(output, "fp").Length == 0 && OutStr(output, "ur").Length == 0, "non-1 flags must not enhance");

        Dictionary<string, object> emptyArgs = new Dictionary<string, object>
        {
            { "ip", f.Host }, { "p", PackPorts(closedPort) }, { "t", "500" }, { "c", "4" }, { "eh", "1500" },
            { "gb", "0" }, { "fp", "0" }, { "ud", "1" }, { "up", PackPorts(udpEchoPort) }, { "uh", "" }, { "ut", "300" }, { "um", "4096" }
        };
        output = ExecPlugin(plugin, emptyArgs, "net.port_scan empty udp payload");
        Require(Equals(OutStr(output, "ok"), "1"), "empty udp payload failed " + OutStr(output, "error_code"));
        JsonElement emptyUdp = ParseJson(OutStr(output, "ur"));
        Require(emptyUdp.GetArrayLength() == 1, "empty udp result size");
        JsonElement emptyItem = emptyUdp[0];
        Require(JInt(emptyItem, "sent_bytes") == 0, "empty udp sent_bytes");
        Require(Equals(JStr(emptyItem, "sent_hex"), ""), "empty udp sent_hex");
        Require(Equals(JStr(emptyItem, "status"), "responded"), "empty udp status " + emptyItem.ToString());
        Require(Equals(JStr(emptyItem, "response_hex"), "6563686f3a"), "empty udp response " + emptyItem.ToString());

        Dictionary<string, object> badHexArgs = new Dictionary<string, object>(emptyArgs);
        badHexArgs["uh"] = "zz";
        output = ExecPlugin(plugin, badHexArgs, "net.port_scan invalid udp payload");
        Require(Equals(OutStr(output, "ok"), "0") && Equals(OutStr(output, "error_code"), "invalid_udp_payload"), "invalid udp payload expected invalid_udp_payload, got " + OutStr(output, "error_code"));

        output = ExecPlugin(plugin, new Dictionary<string, object>
        {
            { "ip", f.Host }, { "p", PackPorts(httpPort) }, { "t", "500" }, { "c", "4" }, { "eh", "1500" },
            { "gb", "1" }, { "fp", "0" }, { "ud", "0" }, { "bt", "500" }, { "bb", "64" }
        }, "net.port_scan banner max bytes");
        Require(Equals(OutStr(output, "ok"), "1"), "banner limit failed");
        JsonElement limited = ParseJson(OutStr(output, "bn"));
        Require(limited.GetArrayLength() == 1, "banner limit size");
        Require(JInt(limited[0], "bytes_read") == 64, "banner max bytes mismatch " + limited[0].ToString());
        Require(JStr(limited[0], "raw_hex").Length == 128, "banner raw_hex max length mismatch " + JStr(limited[0], "raw_hex").Length);
    }

    private static JsonElement CallReconFixture(object plugin, Dictionary<string, object> args)
    {
        Dictionary<string, object> output = ExecPlugin(plugin, args, "net.recon " + Convert.ToString(args["a"]));
        Require(Equals(OutStr(output, "ok"), "1"), "recon " + args["a"] + " failed " + OutStr(output, "error_code") + ":" + OutStr(output, "error_message"));
        Require(Equals(OutStr(output, "b"), "dotnet"), "recon backend mismatch " + OutStr(output, "b"));
        return ParseJson(OutStr(output, "result"));
    }

    private static void VerifyNetFixtureRecon(object plugin)
    {
        NetFixture f = NetFixture.Load();
        if (f == null) return;
        int dnsPort = f.Int("dns_port");
        int httpPort = f.Int("http_banner_port");
        int udpEchoPort = f.Int("udp_echo_port");
        int udpSilentPort = f.Int("udp_silent_port");
        int smbPort = f.Int("smb_port");
        int smb1Port = f.Int("smb1_port");
        int nbPort = f.Int("netbios_port");
        int oxidPort = f.Int("oxid_port");
        int ms17VulnPort = f.Int("ms17_vuln_port");
        int ms17PatchedPort = f.Int("ms17_patched_port");
        string alpha = f.Str("dns_alpha_name");
        string beta = f.Str("dns_beta_name");
        string missing = f.Str("dns_missing_name");
        string fail = f.Str("dns_fail_name");
        string truncated = f.Str("dns_truncated_name");
        string alphaIp = f.Str("dns_alpha_ipv4");
        string betaIp = f.Str("dns_beta_ipv4");
        string dnsAaaa = f.Str("dns_aaaa");
        string dnsCname = f.Str("dns_cname");
        string dnsNs = f.Str("dns_ns");
        string dnsPtr = f.Str("dns_ptr");
        string dnsMxHost = f.Str("dns_mx_host");
        string dnsTxt = f.Str("dns_txt");
        string dnsCaaValue = f.Str("dns_caa_value");
        string dnsSoa = f.Str("dns_soa");

        Dictionary<string, object> dnsBase = new Dictionary<string, object>
        {
            { "a", "dns_query" }, { "s", f.Host }, { "sp", dnsPort.ToString() }, { "t", "2000" }
        };
        string[][] recordChecks = new string[][]
        {
            new string[] { "A", alphaIp }, new string[] { "AAAA", dnsAaaa }, new string[] { "CNAME", dnsCname },
            new string[] { "NS", dnsNs }, new string[] { "PTR", dnsPtr }, new string[] { "MX", dnsMxHost },
            new string[] { "TXT", dnsTxt }, new string[] { "SOA", dnsSoa }, new string[] { "SRV", "443 service.recon.test" },
            new string[] { "CAA", dnsCaaValue }, new string[] { "ANY", alphaIp }
        };
        foreach (string[] rec in recordChecks)
        {
            Dictionary<string, object> qargs = new Dictionary<string, object>(dnsBase);
            qargs["n"] = alpha;
            qargs["rt"] = rec[0];
            JsonElement res = CallReconFixture(plugin, qargs);
            Require(Equals(JStr(res, "action"), "dns_query"), "dns action mismatch " + res.ToString());
            Require(Equals(JStr(res, "status"), "ok"), "dns " + rec[0] + " status " + JStr(res, "status"));
            Require(JInt(res, "rcode") == 0, "dns " + rec[0] + " rcode mismatch " + res.ToString());
            JsonElement answers = res.GetProperty("answers");
            Require(answers.GetArrayLength() >= 1, "dns " + rec[0] + " answers empty");
            Require(HasAnswerData(answers, rec[1]), "dns " + rec[0] + " data missing " + rec[1] + ": " + answers.ToString());
            if (rec[0] == "ANY")
            {
                Require(answers.GetArrayLength() >= 4, "dns ANY answer count " + answers.ToString());
                bool hasTxt = false;
                foreach (JsonElement ans in answers.EnumerateArray()) if (JStr(ans, "type") == "TXT") hasTxt = true;
                Require(hasTxt, "dns ANY missing TXT " + answers.ToString());
            }
        }

        Dictionary<string, object> truncArgs = new Dictionary<string, object>(dnsBase);
        truncArgs["n"] = truncated;
        truncArgs["rt"] = "A";
        JsonElement trunc = CallReconFixture(plugin, truncArgs);
        Require(Equals(JStr(trunc, "status"), "ok"), "dns tcp fallback status " + trunc.ToString());
        Require(!JBool(trunc, "truncated"), "dns tcp fallback truncated " + trunc.ToString());
        Require(HasAnswerData(trunc.GetProperty("answers"), betaIp), "dns tcp fallback failed " + trunc.ToString());

        Dictionary<string, object> missingArgs = new Dictionary<string, object>(dnsBase);
        missingArgs["n"] = missing;
        missingArgs["rt"] = "A";
        JsonElement missingRes = CallReconFixture(plugin, missingArgs);
        Require(Equals(JStr(missingRes, "status"), "nxdomain") && JInt(missingRes, "rcode") == 3, "dns nxdomain mismatch " + missingRes.ToString());
        Require(missingRes.GetProperty("answers").GetArrayLength() == 0, "dns nxdomain answers not empty");

        Dictionary<string, object> failArgs = new Dictionary<string, object>(dnsBase);
        failArgs["n"] = fail;
        failArgs["rt"] = "A";
        JsonElement failRes = CallReconFixture(plugin, failArgs);
        Require(Equals(JStr(failRes, "status"), "servfail") && JInt(failRes, "rcode") == 2, "dns servfail mismatch " + failRes.ToString());

        string nsJson = "[\"" + alpha + "\",\"" + beta + "\",\"" + missing + "\"]";
        JsonElement bulk = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "dns_bulk" }, { "ns", nsJson }, { "rt", "A" }, { "c", "4" },
            { "s", f.Host }, { "sp", dnsPort.ToString() }, { "t", "2000" }
        });
        Require(JInt(bulk, "total") == 3 && JInt(bulk, "resolved") == 2 && JInt(bulk, "failed") == 1, "bulk counts mismatch " + bulk.ToString());
        Dictionary<string, JsonElement> byName = new Dictionary<string, JsonElement>();
        foreach (JsonElement item in bulk.GetProperty("results").EnumerateArray()) byName[JStr(item, "name")] = item;
        Require(byName.ContainsKey(alpha) && Equals(JStr(byName[alpha], "status"), "ok") && HasAnswerData(byName[alpha].GetProperty("answers"), alphaIp), "bulk alpha mismatch " + bulk.ToString());
        Require(byName.ContainsKey(beta) && Equals(JStr(byName[beta], "status"), "ok") && HasAnswerData(byName[beta].GetProperty("answers"), betaIp), "bulk beta mismatch " + bulk.ToString());
        Require(byName.ContainsKey(missing) && Equals(JStr(byName[missing], "status"), "nxdomain"), "bulk missing mismatch " + bulk.ToString());

        JsonElement systemDns = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "dns_query" }, { "n", "localhost" }, { "rt", "A" }, { "rm", "system" }, { "t", "1000" }
        });
        Require(Equals(JStr(systemDns, "resolver_mode"), "system") && Equals(JStr(systemDns, "method"), "system_resolver"), "dns system mode mismatch " + systemDns.ToString());
        Require(Equals(JStr(systemDns, "server"), "") && JInt(systemDns, "server_port") == 0 && Equals(JStr(systemDns, "status"), "ok"), "dns system metadata mismatch " + systemDns.ToString());
        JsonElement systemAddresses = systemDns.GetProperty("addresses");
        Require(systemAddresses.GetArrayLength() > 0 && JInt(systemDns, "address_count") == systemAddresses.GetArrayLength(), "dns system addresses mismatch " + systemDns.ToString());
        JsonElement systemBulk = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "dns_bulk" }, { "ns", "[\"localhost\"]" }, { "rt", "A" }, { "rm", "system" }, { "c", "1" }, { "t", "1000" }
        });
        Require(Equals(JStr(systemBulk, "resolver_mode"), "system") && Equals(JStr(systemBulk, "method"), "system_resolver"), "dns bulk system mode mismatch " + systemBulk.ToString());
        Require(Equals(JStr(systemBulk, "server"), "") && JInt(systemBulk, "server_port") == 0, "dns bulk system metadata mismatch " + systemBulk.ToString());
        JsonElement systemBulkItems = systemBulk.GetProperty("results");
        Require(JInt(systemBulk, "total") == 1 && JInt(systemBulk, "resolved") == 1 && systemBulkItems.GetArrayLength() == 1 && JInt(systemBulkItems[0], "address_count") > 0, "dns bulk system result mismatch " + systemBulk.ToString());

        JsonElement udpEcho = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "udp_probe" }, { "h", f.Host }, { "p", udpEchoPort.ToString() }, { "ph", "68656c6c6f" }, { "t", "800" }, { "m", "4096" }
        });
        Require(Equals(JStr(udpEcho, "status"), "responded"), "udp echo status " + udpEcho.ToString());
        Require(Equals(JStr(udpEcho, "response_hex"), "6563686f3a68656c6c6f"), "udp echo hex " + udpEcho.ToString());
        Require(Equals(JStr(udpEcho, "response_text"), "echo:hello"), "udp echo text " + udpEcho.ToString());
        JsonElement udpEmpty = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "udp_probe" }, { "h", f.Host }, { "p", udpEchoPort.ToString() }, { "ph", "" }, { "t", "800" }, { "m", "4096" }
        });
        Require(Equals(JStr(udpEmpty, "status"), "responded"), "udp empty status " + udpEmpty.ToString());
        Require(JInt(udpEmpty, "sent_bytes") == 0, "udp empty sent_bytes");
        Require(Equals(JStr(udpEmpty, "response_hex"), "6563686f3a"), "udp empty response " + udpEmpty.ToString());
        JsonElement udpSilent = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "udp_probe" }, { "h", f.Host }, { "p", udpSilentPort.ToString() }, { "ph", "68656c6c6f" }, { "t", "200" }, { "m", "4096" }
        });
        Require(Equals(JStr(udpSilent, "status"), "no_response") && Equals(JStr(udpSilent, "error_code"), "timeout"), "udp silent mismatch " + udpSilent.ToString());
        JsonElement udpSent = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "udp_probe" }, { "h", f.Host }, { "p", udpEchoPort.ToString() }, { "ph", "68656c6c6f" }, { "er", "0" }, { "t", "800" }, { "m", "4096" }
        });
        Require(Equals(JStr(udpSent, "status"), "sent") && !JBool(udpSent, "expect_response") && !JBool(udpSent, "response_received") && JInt(udpSent, "response_bytes") == 0, "udp fire-and-forget mismatch " + udpSent.ToString());
        JsonElement tcp = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "tcp_probe" }, { "h", f.Host }, { "p", httpPort.ToString() }, { "t", "2000" }, { "m", "4096" }
        });
        Require(Equals(JStr(tcp, "status"), "connected") && JBool(tcp, "reachable") && JBool(tcp, "connected") && JBool(tcp, "read_response"), "tcp connection mismatch " + tcp.ToString());
        Require(JStr(tcp, "response_text").Contains("HTTP/1.1 200 OK"), "tcp response mismatch " + tcp.ToString());
        JsonElement icmp = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "icmp_probe" }, { "h", "127.0.0.1" }, { "t", "1000" }
        });
        Require(Equals(JStr(icmp, "action"), "icmp_probe") && Equals(JStr(icmp, "host"), "127.0.0.1") && (icmp.GetProperty("reachable").ValueKind == JsonValueKind.True || icmp.GetProperty("reachable").ValueKind == JsonValueKind.False), "icmp result mismatch " + icmp.ToString());
        Require(JStr(icmp, "status").Length > 0 && JStr(icmp, "method").Length > 0 && !JBool(icmp, "output_truncated"), "icmp metadata mismatch " + icmp.ToString());

        Dictionary<string, object> smbArgs = new Dictionary<string, object>
        {
            { "a", "smb_probe" }, { "h", f.Host }, { "p", smbPort.ToString() }, { "t", "2000" }
        };
        JsonElement smb = CallReconFixture(plugin, smbArgs);
        Require(Equals(JStr(smb, "status"), "ok"), "smb status " + smb.ToString());
        Require(Equals(JStr(smb, "dialect"), f.Str("smb2_dialect")), "smb dialect " + smb.ToString());
        Require(JInt(smb, "dialect_id") == 0x0302, "smb dialect_id " + smb.ToString());
        Require(JBool(smb, "signing_enabled") && !JBool(smb, "signing_required"), "smb signing " + smb.ToString());
        Require(Equals(JStr(smb, "server_guid").ToUpperInvariant(), f.Str("smb2_server_guid").ToUpperInvariant()), "smb guid " + smb.ToString());
        Require(Equals(JStr(smb, "security_blob_hex"), HexOf(f.Str("smb2_security"))), "smb security blob " + smb.ToString());
        Dictionary<string, object> smb1Args = new Dictionary<string, object>(smbArgs);
        smb1Args["p"] = smb1Port.ToString();
        JsonElement smb1 = CallReconFixture(plugin, smb1Args);
        Require(Equals(JStr(smb1, "status"), "ok"), "smb1 status " + smb1.ToString());
        Require(Equals(JStr(smb1, "smb_version"), "SMB1"), "smb1 version " + smb1.ToString());
        Require(Equals(JStr(smb1, "dialect"), "NT LM 0.12"), "smb1 dialect " + smb1.ToString());

        JsonElement nb = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "netbios_probe" }, { "h", f.Host }, { "p", nbPort.ToString() }, { "t", "1500" }
        });
        Require(Equals(JStr(nb, "status"), "ok"), "netbios status " + nb.ToString());
        Require(Equals(JStr(nb, "netbios_name"), f.Str("netbios_name")), "netbios name " + nb.ToString());
        Require(Equals(JStr(nb, "workgroup"), f.Str("netbios_workgroup")), "netbios workgroup " + nb.ToString());
        Require(Equals(JStr(nb, "mac_address"), f.Str("netbios_mac")), "netbios mac " + nb.ToString());
        Require(JInt(nb, "name_count") == 2, "netbios count " + nb.ToString());
        bool groupOk = false;
        foreach (JsonElement nm in nb.GetProperty("names").EnumerateArray())
        {
            if (Equals(JStr(nm, "name"), f.Str("netbios_workgroup")) && JBool(nm, "group") && JInt(nm, "flags") == 0x8400) groupOk = true;
        }
        Require(groupOk, "netbios group flags mismatch " + nb.ToString());

        JsonElement oxid = CallReconFixture(plugin, new Dictionary<string, object>
        {
            { "a", "oxid_probe" }, { "h", f.Host }, { "p", oxidPort.ToString() }, { "t", "2000" }
        });
        Require(Equals(JStr(oxid, "status"), "ok"), "oxid status " + oxid.ToString());
        Require(JInt(oxid, "binding_ack_result") == 0, "oxid ack result " + oxid.ToString());
        Require(JBool(oxid, "server_alive"), "oxid server_alive " + oxid.ToString());
        Require(Equals(JStr(oxid, "endpoint"), f.Str("oxid_endpoint")), "oxid endpoint " + oxid.ToString());

        Dictionary<string, object> ms17Args = new Dictionary<string, object>
        {
            { "a", "ms17_probe" }, { "h", f.Host }, { "p", ms17VulnPort.ToString() }, { "t", "4000" }
        };
        JsonElement ms17v = CallReconFixture(plugin, ms17Args);
        Require(Equals(JStr(ms17v, "status"), "vulnerable"), "ms17 vulnerable status " + ms17v.ToString());
        Require(JBool(ms17v, "vulnerable") && !JBool(ms17v, "access_denied"), "ms17 vulnerable flags " + ms17v.ToString());
        Require(JBool(ms17v, "smb1_negotiated") && JBool(ms17v, "session_setup") && JBool(ms17v, "tree_connect") && JBool(ms17v, "pipe_probe_sent"), "ms17 vulnerable steps " + ms17v.ToString());
        Dictionary<string, object> ms17PatchedArgs = new Dictionary<string, object>(ms17Args);
        ms17PatchedArgs["p"] = ms17PatchedPort.ToString();
        JsonElement ms17p = CallReconFixture(plugin, ms17PatchedArgs);
        Require(Equals(JStr(ms17p, "status"), "patched"), "ms17 patched status " + ms17p.ToString());
        Require(!JBool(ms17p, "vulnerable") && JBool(ms17p, "access_denied"), "ms17 patched flags " + ms17p.ToString());
    }

    private static int VerifyDotNetConfigAudit(object plugin, string root, string tag)
    {
        string auditDir = Path.Combine(root, "config_audit_" + tag);
        Directory.CreateDirectory(auditDir);
        string webCfg = Path.Combine(auditDir, "web.config");
        File.WriteAllText(webCfg, @"<?xml version=""1.0"" encoding=""utf-8""?>
<configuration>
  <configProtectedData defaultProvider=""CustomRsaProvider"">
    <providers>
      <add name=""CustomRsaProvider"" type=""System.Configuration.RsaProtectedConfigurationProvider"" keyContainerName=""NoOneInteropRsaContainer"" useMachineContainer=""true"" />
    </providers>
  </configProtectedData>
  <connectionStrings>
    <add name=""AuditDb"" connectionString=""Server=10.0.0.5;Database=prod;User Id=sa;Password=AuditPlaintextPass!99"" />
  </connectionStrings>
  <appSettings>
    <add key=""JwtSigningSecret"" value=""interop-jwt-secret-plain-xyz"" />
  </appSettings>
  <system.web>
    <machineKey validationKey=""AABBCCDDEEFF00112233445566778899AABBCCDDEEFF00112233445566778899"" decryptionKey=""00112233445566778899AABBCCDDEEFF0011223344556677"" validation=""HMACSHA256"" decryption=""AES"" />
    <pages enableViewStateMac=""true"" viewStateEncryptionMode=""Always"" validateRequest=""true"" />
  </system.web>
</configuration>", Encoding.UTF8);

        string poolCfg = Path.Combine(auditDir, "app_pool.config");
        File.WriteAllText(poolCfg, @"<?xml version=""1.0"" encoding=""utf-8""?>
<configuration>
  <system.applicationHost>
    <applicationPools>
      <add name=""AuditInteropPool"" managedRuntimeVersion=""v4.0"" managedPipelineMode=""Integrated"">
        <processModel identityType=""SpecificUser"" userName=""CORP\\svc_audit"" password=""PoolPlainSecret#2026"" />
      </add>
    </applicationPools>
    <sites>
      <site name=""AuditInteropSite"" id=""42"">
        <bindings>
          <binding protocol=""http"" bindingInformation=""*:8080:"" />
        </bindings>
        <application path=""/"" applicationPool=""AuditInteropPool"">
          <virtualDirectory path=""/"" physicalPath=""C:\inetpub\audit"" />
        </application>
      </site>
    </sites>
  </system.applicationHost>
</configuration>", Encoding.UTF8);

        // 1. Invalid action
        var badActOut = ExecPlugin(plugin, new Dictionary<string, object> { { "action", "bogus" } }, "dotnet.config_audit bad action");
        if (!Equals(OutStr(badActOut, "ok"), "0") || !Equals(OutStr(badActOut, "error_code"), "invalid_action"))
        {
            Console.Error.WriteLine("dotnet.config_audit expected invalid_action");
            return 130;
        }

        // 2. allowed_roots rejects out-of-bounds config_path, dangling symlinks, and dangling symlink ancestors
        string outsideDir = Path.Combine(root, "outside_audit_" + tag);
        Directory.CreateDirectory(outsideDir);
        string outsideCfg = Path.Combine(outsideDir, "noone-outside-audit-" + tag + ".config");
        var escapeOut = ExecPlugin(plugin, new Dictionary<string, object>
        {
            { "action", "machine_key" },
            { "config_path", outsideCfg },
            { "allowed_roots", auditDir }
        }, "dotnet.config_audit escape");
        if (!Equals(OutStr(escapeOut, "ok"), "0") || !Equals(OutStr(escapeOut, "error_code"), "path_not_allowed"))
        {
            Console.Error.WriteLine("dotnet.config_audit expected path_not_allowed for out-of-bounds config_path");
            return 131;
        }

        string danglingFile = Path.Combine(auditDir, "dangling.config");
        string danglingDir = Path.Combine(auditDir, "danglingdir");
        try
        {
            File.CreateSymbolicLink(danglingFile, Path.Combine(outsideDir, "missing.config"));
            var danglingFileOut = ExecPlugin(plugin, new Dictionary<string, object>
            {
                { "action", "machine_key" },
                { "config_path", danglingFile },
                { "allowed_roots", auditDir }
            }, "dotnet.config_audit dangling symlink");
            if (!Equals(OutStr(danglingFileOut, "ok"), "0") || !Equals(OutStr(danglingFileOut, "error_code"), "path_not_allowed"))
            {
                Console.Error.WriteLine("dotnet.config_audit expected path_not_allowed for dangling symlink, got ok=" + OutStr(danglingFileOut, "ok") + " code=" + OutStr(danglingFileOut, "error_code"));
                return 137;
            }

            Directory.CreateSymbolicLink(danglingDir, Path.Combine(outsideDir, "missingdir"));
            var danglingDirOut = ExecPlugin(plugin, new Dictionary<string, object>
            {
                { "action", "machine_key" },
                { "config_path", Path.Combine(danglingDir, "web.config") },
                { "allowed_roots", auditDir }
            }, "dotnet.config_audit dangling symlink ancestor");
            if (!Equals(OutStr(danglingDirOut, "ok"), "0") || !Equals(OutStr(danglingDirOut, "error_code"), "path_not_allowed"))
            {
                Console.Error.WriteLine("dotnet.config_audit expected path_not_allowed for dangling symlink ancestor, got ok=" + OutStr(danglingDirOut, "ok") + " code=" + OutStr(danglingDirOut, "error_code"));
                return 138;
            }
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine("dotnet.config_audit dangling symlink setup failed: " + ex.Message);
            return 139;
        }

        // 3. Real local HTTP IMDSv1/v2 fixture + full audit with include_cloud=1
        HttpListener imds = new HttpListener();
        int imdsPort;
        using (TcpListener portProbe = new TcpListener(IPAddress.Loopback, 0))
        {
            portProbe.Start();
            imdsPort = ((IPEndPoint)portProbe.LocalEndpoint).Port;
        }
        string imdsPrefix = "http://127.0.0.1:" + imdsPort + "/";
        imds.Prefixes.Add(imdsPrefix);
        imds.Start();
        System.Threading.Tasks.Task imdsTask = System.Threading.Tasks.Task.Run(() =>
        {
            while (imds.IsListening)
            {
                try
                {
                    HttpListenerContext ctx = imds.GetContext();
                    string path = ctx.Request.Url.AbsolutePath;
                    string respText = "";
                    int status = 200;
                    if (ctx.Request.HttpMethod == "PUT" && path == "/latest/api/token")
                    {
                        respText = "interop-imdsv2-token-plain";
                    }
                    else if (path == "/latest/meta-data/iam/security-credentials/")
                    {
                        respText = "interop-iam-role\n";
                    }
                    else if (path == "/latest/meta-data/iam/security-credentials/interop-iam-role")
                    {
                        respText = "{\"Code\":\"Success\",\"AccessKeyId\":\"AKIAINTEROPPLAINKEY\",\"SecretAccessKey\":\"interopSecretKeyPlain123\",\"Token\":\"interopSessionTokPlain\"}";
                    }
                    else
                    {
                        status = 404;
                    }
                    byte[] body = Encoding.UTF8.GetBytes(respText);
                    ctx.Response.StatusCode = status;
                    ctx.Response.ContentLength64 = body.Length;
                    ctx.Response.OutputStream.Write(body, 0, body.Length);
                    ctx.Response.Close();
                }
                catch { break; }
            }
        });

        try
        {
            var auditArgs = new Dictionary<string, object>
            {
                { "action", "audit" },
                { "config_path", webCfg },
                { "allowed_roots", auditDir },
                { "include_cloud", "1" },
                { "timeout_ms", "4000" },
                { "imds_url", imdsPrefix.TrimEnd('/') }
            };
            var auditOut = ExecPlugin(plugin, auditArgs, "dotnet.config_audit full");
            if (!Equals(OutStr(auditOut, "ok"), "1") || !Equals(OutStr(auditOut, "machine_key_present"), "1"))
            {
                Console.Error.WriteLine("dotnet.config_audit full failed: " + OutStr(auditOut, "error_code") + " " + OutStr(auditOut, "error_message"));
                return 132;
            }
            string auditJson = DecodeConfigAuditPayload(auditOut);
            if (auditJson.IndexOf("AuditPlaintextPass!99", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("interop-jwt-secret-plain-xyz", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("AABBCCDDEEFF00112233445566778899AABBCCDDEEFF00112233445566778899", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("NoOneInteropRsaContainer", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("AKIAINTEROPPLAINKEY", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("interopSecretKeyPlain123", StringComparison.Ordinal) < 0 ||
                auditJson.IndexOf("interop-imdsv2-token-plain", StringComparison.Ordinal) < 0)
            {
                Console.Error.WriteLine("dotnet.config_audit omitted plaintext values: " + auditJson);
                return 133;
            }

            // 4. iis_config dimension with APP_POOL_CONFIG XML
            var iisOut = ExecPlugin(plugin, new Dictionary<string, object>
            {
                { "action", "iis_config" },
                { "config_path", poolCfg },
                { "allowed_roots", auditDir }
            }, "dotnet.config_audit iis_config");
            if (!Equals(OutStr(iisOut, "ok"), "1") || !Equals(OutStr(iisOut, "iis_site_count"), "1"))
            {
                Console.Error.WriteLine("dotnet.config_audit iis_config failed");
                return 134;
            }
            string iisJson = DecodeConfigAuditPayload(iisOut);
            if (iisJson.IndexOf("AuditInteropPool", StringComparison.Ordinal) < 0 ||
                iisJson.IndexOf("PoolPlainSecret#2026", StringComparison.Ordinal) < 0 ||
                iisJson.IndexOf("AuditInteropSite", StringComparison.Ordinal) < 0)
            {
                Console.Error.WriteLine("dotnet.config_audit iis_config missing plaintext pool credentials: " + iisJson);
                return 135;
            }
        }
        finally
        {
            try { imds.Stop(); imds.Close(); } catch { }
            try { imdsTask.Wait(1000); } catch { }
        }

        if (!plugin.Equals(new object[] { "close" })) return 136;
        return 0;
    }

    private static string DecodeConfigAuditPayload(Dictionary<string, object> output)
    {
        if (!output.ContainsKey("d") || output["d"] == null) return "";
        byte[] raw = output["d"] as byte[] ?? Encoding.UTF8.GetBytes(Convert.ToString(output["d"]) ?? "");
        string z = OutStr(output, "z");
        if (z == "g")
        {
            using (var ms = new MemoryStream(raw))
            using (var gz = new GZipStream(ms, CompressionMode.Decompress))
            using (var dst = new MemoryStream())
            {
                gz.CopyTo(dst);
                raw = dst.ToArray();
            }
        }
        return Encoding.UTF8.GetString(raw);
    }

    private static string DecodeDbPayload(Dictionary<string, object> output)
    {
        if (output.ContainsKey("rj") && output["rj"] != null)
        {
            byte[] raw = output["rj"] as byte[] ?? Encoding.UTF8.GetBytes(output["rj"] as string ?? "");
            string z = output.ContainsKey("z") ? (output["z"] as string ?? "") : "";
            if (z == "g")
            {
                using (var ms = new MemoryStream(raw))
                using (var gz = new GZipStream(ms, CompressionMode.Decompress))
                using (var dst = new MemoryStream())
                {
                    gz.CopyTo(dst);
                    raw = dst.ToArray();
                }
            }
            if (output.ContainsKey("sz"))
            {
                int expected = int.Parse(Convert.ToString(output["sz"]));
                if (raw.Length != expected) throw new InvalidOperationException("db.manager sz mismatch: " + raw.Length + " != " + expected);
            }
            return Encoding.UTF8.GetString(raw);
        }
        if (output.ContainsKey("d") && output["d"] != null)
        {
            string dStr = output["d"] is byte[] db ? Encoding.UTF8.GetString(db) : Convert.ToString(output["d"]);
            if (dStr.StartsWith("gz64:", StringComparison.Ordinal))
            {
                byte[] comp = Convert.FromBase64String(dStr.Substring(5).Trim());
                using (var ms = new MemoryStream(comp))
                using (var gz = new GZipStream(ms, CompressionMode.Decompress))
                using (var dst = new MemoryStream())
                {
                    gz.CopyTo(dst);
                    return Encoding.UTF8.GetString(dst.ToArray());
                }
            }
            return dStr;
        }
        return "";
    }

    private static byte[] BuildEncryptedRawZip(string entryName, string payloadStr, int mode, string password, bool dataDescriptor)
    {
        byte[] name = Encoding.UTF8.GetBytes(entryName);
        byte[] plain = Encoding.UTF8.GetBytes(payloadStr);
        byte[] pw = Encoding.UTF8.GetBytes(password);
        uint crc = ComputeCrc32(plain);
        byte crcHigh = (byte)((crc >> 24) & 0xFFU);
        ushort dosTime = (ushort)((((crcHigh ^ 0x55) & 0xFF) << 8) | 0x21);
        byte checkByte = dataDescriptor ? (byte)((dosTime >> 8) & 0xFF) : crcHigh;
        ushort flags = dataDescriptor ? (ushort)0x0809 : (ushort)0x0801;

        uint[] tbl = new uint[256];
        for (uint i = 0; i < 256; i++)
        {
            uint c = i;
            for (int k = 0; k < 8; k++) c = ((c & 1U) != 0) ? (0xEDB88320U ^ (c >> 1)) : (c >> 1);
            tbl[i] = c;
        }
        uint k0 = 0x12345678U, k1 = 0x23456789U, k2 = 0x34567890U;
        for (int i = 0; i < pw.Length; i++)
        {
            k0 = tbl[(k0 ^ pw[i]) & 0xFFU] ^ (k0 >> 8);
            k1 = unchecked((k1 + (k0 & 0xFFU)) * 134775813U + 1U);
            k2 = tbl[(k2 ^ (k1 >> 24)) & 0xFFU] ^ (k2 >> 8);
        }
        byte[] enc = new byte[12 + plain.Length];
        for (int i = 0; i < enc.Length; i++)
        {
            byte p = i < 11 ? (byte)((i * 19 + 7) & 0xFF) : (i == 11 ? checkByte : plain[i - 12]);
            uint tmp = (k2 | 2U) & 0xFFFFU;
            byte kb = (byte)(unchecked(tmp * (tmp ^ 1U)) >> 8);
            enc[i] = (byte)(p ^ kb);
            k0 = tbl[(k0 ^ p) & 0xFFU] ^ (k0 >> 8);
            k1 = unchecked((k1 + (k0 & 0xFFU)) * 134775813U + 1U);
            k2 = tbl[(k2 ^ (k1 >> 24)) & 0xFFU] ^ (k2 >> 8);
        }

        var body = new MemoryStream();
        var cd = new MemoryStream();
        WriteU32(body, 0x04034b50u);
        WriteU16(body, 20);
        WriteU16(body, flags);
        WriteU16(body, 0);
        WriteU16(body, dosTime);
        WriteU16(body, 0x0021);
        WriteU32(body, dataDescriptor ? 0u : crc);
        WriteU32(body, dataDescriptor ? 0u : (uint)enc.Length);
        WriteU32(body, dataDescriptor ? 0u : (uint)plain.Length);
        WriteU16(body, (ushort)name.Length);
        WriteU16(body, 0);
        body.Write(name, 0, name.Length);
        body.Write(enc, 0, enc.Length);
        if (dataDescriptor)
        {
            WriteU32(body, 0x08074b50u);
            WriteU32(body, crc);
            WriteU32(body, (uint)enc.Length);
            WriteU32(body, (uint)plain.Length);
        }

        WriteU32(cd, 0x02014b50u);
        WriteU16(cd, (3 << 8) | 20);
        WriteU16(cd, 20);
        WriteU16(cd, flags);
        WriteU16(cd, 0);
        WriteU16(cd, dosTime);
        WriteU16(cd, 0x0021);
        WriteU32(cd, crc);
        WriteU32(cd, (uint)enc.Length);
        WriteU32(cd, (uint)plain.Length);
        WriteU16(cd, (ushort)name.Length);
        WriteU16(cd, 0);
        WriteU16(cd, 0);
        WriteU16(cd, 0);
        WriteU16(cd, 0);
        WriteU32(cd, (uint)(mode << 16));
        WriteU32(cd, 0u);
        cd.Write(name, 0, name.Length);

        var outMs = new MemoryStream();
        byte[] bodyBytes = body.ToArray();
        byte[] cdBytes = cd.ToArray();
        outMs.Write(bodyBytes, 0, bodyBytes.Length);
        outMs.Write(cdBytes, 0, cdBytes.Length);
        WriteU32(outMs, 0x06054b50u);
        WriteU16(outMs, 0);
        WriteU16(outMs, 0);
        WriteU16(outMs, 1);
        WriteU16(outMs, 1);
        WriteU32(outMs, (uint)cdBytes.Length);
        WriteU32(outMs, (uint)bodyBytes.Length);
        WriteU16(outMs, 0);
        return outMs.ToArray();
    }

    private static byte[] BuildRawZip(List<Tuple<string, string, int>> entries)
    {
        var body = new MemoryStream();
        var cd = new MemoryStream();
        foreach (var e in entries)
        {
            byte[] name = Encoding.UTF8.GetBytes(e.Item1);
            byte[] data = Encoding.UTF8.GetBytes(e.Item2);
            uint crc = ComputeCrc32(data);
            uint offset = (uint)body.Length;
            WriteU32(body, 0x04034b50u);
            WriteU16(body, 20);
            WriteU16(body, 0x0800);
            WriteU16(body, 0);
            WriteU16(body, 0);
            WriteU16(body, 0x0021);
            WriteU32(body, crc);
            WriteU32(body, (uint)data.Length);
            WriteU32(body, (uint)data.Length);
            WriteU16(body, (ushort)name.Length);
            WriteU16(body, 0);
            body.Write(name, 0, name.Length);
            body.Write(data, 0, data.Length);

            WriteU32(cd, 0x02014b50u);
            WriteU16(cd, (3 << 8) | 20);
            WriteU16(cd, 20);
            WriteU16(cd, 0x0800);
            WriteU16(cd, 0);
            WriteU16(cd, 0);
            WriteU16(cd, 0x0021);
            WriteU32(cd, crc);
            WriteU32(cd, (uint)data.Length);
            WriteU32(cd, (uint)data.Length);
            WriteU16(cd, (ushort)name.Length);
            WriteU16(cd, 0);
            WriteU16(cd, 0);
            WriteU16(cd, 0);
            WriteU16(cd, 0);
            WriteU32(cd, ((uint)e.Item3) << 16);
            WriteU32(cd, offset);
            cd.Write(name, 0, name.Length);
        }
        uint cdOffset = (uint)body.Length;
        byte[] cdBytes = cd.ToArray();
        body.Write(cdBytes, 0, cdBytes.Length);
        WriteU32(body, 0x06054b50u);
        WriteU16(body, 0);
        WriteU16(body, 0);
        WriteU16(body, (ushort)entries.Count);
        WriteU16(body, (ushort)entries.Count);
        WriteU32(body, (uint)cdBytes.Length);
        WriteU32(body, cdOffset);
        WriteU16(body, 0);
        return body.ToArray();
    }

    private static void WriteU16(Stream s, ushort v)
    {
        s.WriteByte((byte)(v & 0xFF));
        s.WriteByte((byte)((v >> 8) & 0xFF));
    }

    private static void WriteU32(Stream s, uint v)
    {
        s.WriteByte((byte)(v & 0xFF));
        s.WriteByte((byte)((v >> 8) & 0xFF));
        s.WriteByte((byte)((v >> 16) & 0xFF));
        s.WriteByte((byte)((v >> 24) & 0xFF));
    }

    private static uint ComputeCrc32(byte[] data)
    {
        uint crc = 0xFFFFFFFFu;
        for (int i = 0; i < data.Length; i++)
        {
            crc ^= data[i];
            for (int b = 0; b < 8; b++)
            {
                crc = (crc & 1u) != 0 ? (crc >> 1) ^ 0xEDB88320u : (crc >> 1);
            }
        }
        return ~crc;
    }

    private static bool CreateWindowsJunction(string linkPath, string targetDir)
    {
        try
        {
            using (var proc = new System.Diagnostics.Process())
            {
                proc.StartInfo.FileName = "cmd.exe";
                proc.StartInfo.Arguments = "/c mklink /J \"" + linkPath + "\" \"" + targetDir + "\"";
                proc.StartInfo.UseShellExecute = false;
                proc.StartInfo.RedirectStandardOutput = true;
                proc.StartInfo.RedirectStandardError = true;
                proc.Start();
                proc.WaitForExit(15000);
                return proc.ExitCode == 0 && Directory.Exists(linkPath);
            }
        }
        catch
        {
            return false;
        }
    }

    private sealed class Sink
    {
        public readonly StringBuilder Stdout = new StringBuilder();
        public readonly StringBuilder Stderr = new StringBuilder();
        public long ExitCode = -1;

        public override bool Equals(object value)
        {
            if (!(value is object[] args) || args.Length != 2) return false;
            string action = args[0] as string;
            if (action == "data" && args[1] is Dictionary<string, object>) return true;
            if (action == "fin") { ExitCode = Convert.ToInt64(args[1]); return true; }
            byte[] bytes = args[1] as byte[];
            if (bytes == null) return false;
            if (action == "stdout") { Stdout.Append(Encoding.UTF8.GetString(bytes)); return true; }
            if (action == "stderr") { Stderr.Append(Encoding.UTF8.GetString(bytes)); return true; }
            return false;
        }
        public override int GetHashCode() { return 0; }
    }
}
