using System;
using System.Collections.Generic;
using System.IO;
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
                else
                {
                    argsMap = new Dictionary<string, object> { { "cmd", "printf nested-dotnet" }, { "cwd", root }, { "timeout_ms", 5000 } };
                    if (!plugin.Equals(new object[] { "exec", argsMap, output }) || !(output["exit_code"] is long) || !(output["truncated"] is bool)) return 6;
                    if (((string)output["stdout"]).Trim() != "nested-dotnet") { Console.Error.WriteLine("cmd output: " + output["stdout"] + " error: " + output["stderr"] + " code: " + output["exit_code"]); return 7; }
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
            Console.WriteLine("Verified fs.manager, cmd.exec and net.port_scan nested NTLV ABI and stream entry");
            return 0;
        }
        finally { Directory.Delete(root, true); }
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
