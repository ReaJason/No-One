using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Text;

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
                    if (!plugin.Equals(new object[] { "close" })) return 43;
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
            Console.WriteLine("Verified fs.manager, cmd.exec, net.port_scan, diag.sys_info, sys.proc_net, net.http_repeater, db.manager and db.inspector nested NTLV ABI and stream entry");
            return 0;
        }
        finally { Directory.Delete(root, true); }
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
