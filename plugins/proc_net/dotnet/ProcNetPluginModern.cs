#if !OS_LINUX && !OS_UNIX && !OS_WINDOWS
#define OS_UNIX
#endif

using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Text;
#if !OS_LINUX
using System.Threading.Tasks;
#endif
#if OS_WINDOWS
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
#endif

public sealed class NoOnePlugin
{
    private const int DefTimeoutMs = 8000;
    private const int MaxTimeoutMs = 20000;
    private const int MaxProcs = 2048;
    private const int MaxPorts = 4096;
#if !OS_WINDOWS
    private const int MaxCmdlineBytes = 4096;
    private const int MaxProcTextChars = 2 * 1024 * 1024;
#endif
#if !OS_LINUX
    private const int MaxCmdChars = 1024 * 1024;
#endif

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        if (obj is not object[] ctx || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        if (ctx[1] is Dictionary<string, object> nestedArgs && ctx[2] is Dictionary<string, object> nestedOut)
        {
            RunCollect(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        if (ctx[1] is Dictionary<string, byte[]> legacyArgs && ctx[2] is Dictionary<string, byte[]> legacyOut)
        {
            RunCollect(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() => 0x50524E54;

    private static void RunCollect(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string mode = ArgStr(args, "m", "all").Trim().ToLowerInvariant();
        if (mode != "proc" && mode != "net") mode = "all";
#if !OS_LINUX
        int timeoutMs = Math.Clamp(ArgInt(args, "t", DefTimeoutMs), 1000, MaxTimeoutMs);
#endif
        bool wantProc = mode != "net";
        bool wantNet = mode != "proc";

        string pf = "", nf = "", backend = "", procText = "", netText = "", uidText = "", pw = "", nw = "";
        bool truncated = false;
        string osTag;

        try
        {
#if OS_LINUX
            osTag = "linux";
            backend = "procfs";
            CollectLinuxProc(wantProc, wantNet, out procText, out netText, out uidText, out truncated);
            if (wantProc) pf = "lp";
            if (wantNet) nf = "ln";
#elif OS_UNIX
            if (Directory.Exists("/proc/self"))
            {
                osTag = "linux";
                backend = "procfs";
                CollectLinuxProc(wantProc, wantNet, out procText, out netText, out uidText, out truncated);
                if (wantProc) pf = "lp";
                if (wantNet) nf = "ln";
            }
            else
            {
                osTag = OperatingSystem.IsMacOS() ? "darwin" : "unix";
                backend = "unix-cmd";
                if (wantProc)
                {
                    pf = "ps";
                    string psBin = File.Exists("/bin/ps") ? "/bin/ps" : "ps";
                    procText = ExecCmd(psBin, new string[] { "-axww", "-o", "pid=,ppid=,rss=,user=,args=" }, timeoutMs, out string err);
                    if (err != null) pw = err;
                }
                if (wantNet)
                {
                    nf = "lf";
                    string lsofBin = File.Exists("/usr/sbin/lsof") ? "/usr/sbin/lsof"
                        : (File.Exists("/usr/bin/lsof") ? "/usr/bin/lsof" : "lsof");
                    netText = ExecCmd(lsofBin, new string[] { "-nP", "-iTCP", "-iUDP", "-F", "pPnT" }, timeoutMs, out string err);
                    if (err != null) nw = err;
                }
            }
#elif OS_WINDOWS
            osTag = "windows";
            backend = "win-cmd";
            if (wantProc)
            {
                procText = CollectWinProcs(timeoutMs, out pf, out string procErr, ref truncated);
                if (procErr != null) pw = procErr;
                if (pf == "wm") backend = "dotnet-proc+netstat";
            }
            if (wantNet)
            {
                nf = "wn";
                string raw = ExecCmd("netstat.exe", new string[] { "-ano" }, timeoutMs, out string netErr);
                if (netErr == null) netText = FilterNetstat(raw);
                if (netErr != null || netText.Length == 0)
                {
                    string fb = CollectWinIpGlobal(ref truncated);
                    if (fb.Length > 0)
                    {
                        netText = fb;
                        netErr = null;
                        backend = pf == "wm" ? "dotnet-proc+ipglobal" : "dotnet-ipglobal";
                    }
                }
                if (netErr != null) nw = netErr;
            }
#endif
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "collect_failed", ex.GetType().Name + ": " + ex.Message);
            return;
        }

        if ((wantProc && procText.Length == 0 && pw.Length > 0) && (!wantNet || (netText.Length == 0 && nw.Length > 0)))
        {
            SetErr(objOut, binOut, "collect_failed", pw.Length > 0 ? pw : nw);
            return;
        }

        byte[] pBytes = Encoding.UTF8.GetBytes(procText);
        byte[] nBytes = Encoding.UTF8.GetBytes(netText);
        string zFlag = "0";
        if (pBytes.Length + nBytes.Length > 512)
        {
            byte[] zp = pBytes.Length > 0 ? GzipBytes(pBytes) : pBytes;
            byte[] zn = nBytes.Length > 0 ? GzipBytes(nBytes) : nBytes;
            if (zp != null && zn != null && (zp.Length + zn.Length < pBytes.Length + nBytes.Length))
            {
                pBytes = zp;
                nBytes = zn;
                zFlag = "g";
            }
        }

        PutStr(objOut, binOut, "ok", "1");
        PutStr(objOut, binOut, "os", osTag);
        PutStr(objOut, binOut, "pf", pf);
        PutStr(objOut, binOut, "nf", nf);
        PutBytes(objOut, binOut, "p", pBytes);
        PutBytes(objOut, binOut, "n", nBytes);
        if (uidText.Length > 0) PutStr(objOut, binOut, "u", uidText);
        PutStr(objOut, binOut, "z", zFlag);
        PutStr(objOut, binOut, "b", backend);
        PutStr(objOut, binOut, "ms", sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture));
        if (truncated) PutStr(objOut, binOut, "tr", "1");
        if (pw.Length > 0) PutStr(objOut, binOut, "pw", pw);
        if (nw.Length > 0) PutStr(objOut, binOut, "nw", nw);
    }

#if OS_UNIX
    private static void CollectLinuxProc(
        bool wantProc, bool wantNet,
        out string procText, out string netText, out string uidText, out bool truncated)
    {
        truncated = false;
        List<string[]> netRows = new List<string[]>();
        HashSet<string> needInodes = new HashSet<string>(StringComparer.Ordinal);

        if (wantNet)
        {
            (string Tag, string Path)[] files = new (string, string)[]
            {
                ("t", "/proc/net/tcp"),
                ("t6", "/proc/net/tcp6"),
                ("u", "/proc/net/udp"),
                ("u6", "/proc/net/udp6")
            };
            for (int f = 0; f < files.Length; f++)
            {
                string raw = ReadTextFile(files[f].Path, 512 * 1024);
                if (raw.Length == 0) continue;
                string[] lines = raw.Split('\n');
                for (int i = 1; i < lines.Length; i++)
                {
                    string line = lines[i].Trim();
                    if (line.Length == 0) continue;
                    string[] cols = SplitWS(line);
                    if (cols.Length < 10) continue;
                    if (netRows.Count >= MaxPorts) { truncated = true; break; }
                    string ino = cols[9];
                    netRows.Add(new string[] { files[f].Tag, cols[1], cols[2], cols[3], ino });
                    if (ino != "0") needInodes.Add(ino);
                }
            }
        }

        Dictionary<string, string> inodeToPid = new Dictionary<string, string>(StringComparer.Ordinal);
        HashSet<string> usedUids = new HashSet<string>(StringComparer.Ordinal);
        StringBuilder procSb = new StringBuilder();
        int procCount = 0;

        string[] dirs = Array.Empty<string>();
        try { dirs = Directory.GetDirectories("/proc"); } catch { }
        for (int i = 0; i < dirs.Length; i++)
        {
            string dir = dirs[i];
            string pid = Path.GetFileName(dir);
            if (!IsDigits(pid)) continue;
            if (wantProc)
            {
                if (procCount < MaxProcs && procSb.Length < MaxProcTextChars)
                {
                    string st = ReadTextFile(Path.Combine(dir, "status"), 2048);
                    if (st.Length > 0)
                    {
                        string name = "", state = "", ppid = "0", uid = "", rss = "0";
                        string[] lines = st.Split('\n');
                        for (int j = 0; j < lines.Length; j++)
                        {
                            string l = lines[j];
                            if (l.StartsWith("Name:", StringComparison.Ordinal)) name = CleanTab(l.Substring(5).Trim());
                            else if (l.StartsWith("State:", StringComparison.Ordinal)) { string v = l.Substring(6).Trim(); if (v.Length > 0) state = v.Substring(0, 1); }
                            else if (l.StartsWith("PPid:", StringComparison.Ordinal)) ppid = l.Substring(5).Trim();
                            else if (l.StartsWith("Uid:", StringComparison.Ordinal)) { string[] u = SplitWS(l.Substring(4).Trim()); if (u.Length > 0) uid = u[0]; }
                            else if (l.StartsWith("VmRSS:", StringComparison.Ordinal)) { string[] r = SplitWS(l.Substring(6).Trim()); if (r.Length > 0) rss = r[0]; }
                        }
                        if (uid.Length > 0) usedUids.Add(uid);
                        string cmd = ReadCmdline(Path.Combine(dir, "cmdline"), MaxCmdlineBytes);
                        procSb.Append(pid).Append('\t').Append(ppid).Append('\t').Append(uid)
                            .Append('\t').Append(state).Append('\t').Append(rss)
                            .Append('\t').Append(name).Append('\t').Append(cmd).Append('\n');
                        procCount++;
                    }
                }
                else { truncated = true; }
            }

            if (needInodes.Count > 0 && inodeToPid.Count < needInodes.Count)
            {
                string[] fds = null;
                try { fds = Directory.GetFiles(Path.Combine(dir, "fd")); } catch { }
                if (fds != null)
                {
                    for (int k = 0; k < fds.Length; k++)
                    {
                        try
                        {
                            string target = new FileInfo(fds[k]).LinkTarget;
                            if (string.IsNullOrEmpty(target)) continue;
                            int idx = target.IndexOf("socket:[", StringComparison.Ordinal);
                            if (idx < 0) continue;
                            int end = target.IndexOf(']', idx + 8);
                            if (end <= idx + 8) continue;
                            string ino = target.Substring(idx + 8, end - (idx + 8));
                            if (needInodes.Contains(ino) && !inodeToPid.ContainsKey(ino))
                                inodeToPid[ino] = pid;
                        }
                        catch { }
                    }
                }
            }
        }

        StringBuilder netSb = new StringBuilder();
        for (int i = 0; i < netRows.Count; i++)
        {
            string[] row = netRows[i];
            if (!inodeToPid.TryGetValue(row[4], out string pid)) pid = "0";
            netSb.Append(row[0]).Append('\t').Append(row[1]).Append('\t').Append(row[2])
                .Append('\t').Append(row[3]).Append('\t').Append(pid).Append('\n');
        }

        StringBuilder uidSb = new StringBuilder();
        if (usedUids.Count > 0)
        {
            string pwRaw = ReadTextFile("/etc/passwd", 65536);
            if (pwRaw.Length > 0)
            {
                string[] lines = pwRaw.Split('\n');
                for (int i = 0; i < lines.Length; i++)
                {
                    string[] cols = lines[i].Split(':');
                    if (cols.Length >= 3 && usedUids.Contains(cols[2]))
                        uidSb.Append(cols[2]).Append('\t').Append(cols[0]).Append('\n');
                }
            }
        }

        procText = procSb.ToString();
        netText = netSb.ToString();
        uidText = uidSb.ToString();
    }

    private static string ReadTextFile(string path, int maxBytes)
    {
        try
        {
            using FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            byte[] buf = new byte[Math.Min(maxBytes, 4096)];
            using MemoryStream ms = new MemoryStream();
            int n;
            while (ms.Length < maxBytes && (n = fs.Read(buf, 0, Math.Min(buf.Length, maxBytes - (int)ms.Length))) > 0)
                ms.Write(buf, 0, n);
            return Encoding.UTF8.GetString(ms.ToArray());
        }
        catch { return ""; }
    }

    private static string ReadCmdline(string path, int maxBytes)
    {
        try
        {
            using FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            byte[] buf = new byte[maxBytes];
            int total = 0;
            while (total < maxBytes)
            {
                int n = fs.Read(buf, total, maxBytes - total);
                if (n <= 0) break;
                total += n;
            }
            if (total <= 0) return "";
            for (int i = 0; i < total; i++)
            {
                byte b = buf[i];
                if (b == 0 || b == (byte)'\t' || b == (byte)'\r' || b == (byte)'\n') buf[i] = (byte)' ';
            }
            return Encoding.UTF8.GetString(buf, 0, total).Trim();
        }
        catch { return ""; }
    }

    private static string[] SplitWS(string s) =>
        s.Split(new char[] { ' ', '\t', '\r' }, StringSplitOptions.RemoveEmptyEntries);

    private static bool IsDigits(string s)
    {
        if (string.IsNullOrEmpty(s)) return false;
        for (int i = 0; i < s.Length; i++) { if (s[i] < '0' || s[i] > '9') return false; }
        return true;
    }
#endif

#if OS_WINDOWS
    private static string CollectWinProcs(int timeoutMs, out string pf, out string err, ref bool truncated)
    {
        err = null;
        try
        {
            Process[] procs = Process.GetProcesses();
            if (procs != null && procs.Length > 0)
            {
                StringBuilder sb = new StringBuilder();
                if (procs.Length > MaxProcs) truncated = true;
                int limit = Math.Min(procs.Length, MaxProcs);
                for (int i = 0; i < limit; i++)
                {
                    Process p = procs[i];
                    try
                    {
                        long memKb = 0;
                        try { memKb = p.WorkingSet64 / 1024; } catch { }
                        string name = "";
                        try { name = CleanTab(p.ProcessName); } catch { }
                        sb.Append(p.Id).Append("\t0\t").Append(memKb).Append('\t').Append(name).Append("\t\n");
                    }
                    catch { }
                    finally { try { p.Dispose(); } catch { } }
                }
                for (int i = limit; i < procs.Length; i++) { try { procs[i].Dispose(); } catch { } }
                pf = "wm";
                return sb.ToString();
            }
        }
        catch { }

        pf = "wt";
        return ExecCmd("tasklist.exe", new string[] { "/FO", "CSV", "/NH" }, timeoutMs, out err);
    }

    private static string FilterNetstat(string raw)
    {
        StringBuilder sb = new StringBuilder();
        string[] lines = raw.Split('\n');
        for (int i = 0; i < lines.Length; i++)
        {
            string l = lines[i].Trim();
            if (l.StartsWith("TCP", StringComparison.Ordinal) || l.StartsWith("UDP", StringComparison.Ordinal))
                sb.Append(l).Append('\n');
        }
        return sb.ToString();
    }

    private static string CollectWinIpGlobal(ref bool truncated)
    {
        try
        {
            IPGlobalProperties props = IPGlobalProperties.GetIPGlobalProperties();
            StringBuilder sb = new StringBuilder();
            int count = 0;
            HashSet<string> listenSeen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);

            IPEndPoint[] tcpListeners = props.GetActiveTcpListeners();
            for (int i = 0; i < tcpListeners.Length; i++)
            {
                if (count >= MaxPorts) { truncated = true; return sb.ToString(); }
                IPEndPoint ep = tcpListeners[i];
                string epStr = ep.ToString();
                if (!listenSeen.Add(epStr)) continue;
                string zeroRemote = ep.AddressFamily == AddressFamily.InterNetworkV6 ? "[::]:0" : "0.0.0.0:0";
                sb.Append("TCP ").Append(epStr).Append(' ').Append(zeroRemote).Append(" LISTENING 0\n");
                count++;
            }

            TcpConnectionInformation[] tcpConns = props.GetActiveTcpConnections();
            for (int i = 0; i < tcpConns.Length; i++)
            {
                if (count >= MaxPorts) { truncated = true; return sb.ToString(); }
                TcpConnectionInformation c = tcpConns[i];
                sb.Append("TCP ").Append(c.LocalEndPoint).Append(' ').Append(c.RemoteEndPoint)
                    .Append(' ').Append(MapTcpState(c.State)).Append(" 0\n");
                count++;
            }

            IPEndPoint[] udpListeners = props.GetActiveUdpListeners();
            for (int i = 0; i < udpListeners.Length; i++)
            {
                if (count >= MaxPorts) { truncated = true; return sb.ToString(); }
                sb.Append("UDP ").Append(udpListeners[i]).Append(" *:* 0\n");
                count++;
            }

            return sb.ToString();
        }
        catch { return ""; }
    }

    private static string MapTcpState(TcpState state) => state switch
    {
        TcpState.Established => "ESTABLISHED",
        TcpState.SynSent => "SYN_SENT",
        TcpState.SynReceived => "SYN_RECV",
        TcpState.FinWait1 => "FIN_WAIT1",
        TcpState.FinWait2 => "FIN_WAIT2",
        TcpState.TimeWait => "TIME_WAIT",
        TcpState.Closed => "CLOSED",
        TcpState.CloseWait => "CLOSE_WAIT",
        TcpState.LastAck => "LAST_ACK",
        TcpState.Listen => "LISTENING",
        TcpState.Closing => "CLOSING",
        _ => "UNKNOWN"
    };
#endif

#if !OS_LINUX
    private static string ExecCmd(string fileName, string[] arguments, int timeoutMs, out string err)
    {
        err = null;
        ProcessStartInfo psi = new ProcessStartInfo
        {
            FileName = fileName,
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
            CreateNoWindow = true
        };
        for (int i = 0; i < arguments.Length; i++) psi.ArgumentList.Add(arguments[i]);

        using Process proc = new Process { StartInfo = psi };
        try
        {
            if (!proc.Start()) { err = "failed to start process"; return ""; }
            Task<string> readTask = proc.StandardOutput.ReadToEndAsync();
            Task<string> errTask = proc.StandardError.ReadToEndAsync();
            if (!proc.WaitForExit(timeoutMs))
            {
                try { proc.Kill(entireProcessTree: true); } catch { }
                err = "command timed out";
                return "";
            }
            proc.WaitForExit();
            string stdout = readTask.GetAwaiter().GetResult();
            string stderr = errTask.GetAwaiter().GetResult();
            int exitCode = proc.ExitCode;
            if (exitCode != 0)
            {
                bool isEmptyLsof = exitCode == 1 && fileName.IndexOf("lsof", StringComparison.Ordinal) >= 0 && stdout.Length == 0 && stderr.Trim().Length == 0;
                if (!isEmptyLsof)
                {
                    string detail = stderr.Trim();
                    if (detail.Length > 512) detail = detail.Substring(0, 512);
                    err = detail.Length > 0
                        ? ("command exited with code " + exitCode.ToString(CultureInfo.InvariantCulture) + ": " + detail)
                        : ("command exited with code " + exitCode.ToString(CultureInfo.InvariantCulture));
                    return "";
                }
            }
            return stdout.Length > MaxCmdChars ? stdout.Substring(0, MaxCmdChars) : stdout;
        }
        catch (Exception ex)
        {
            try { proc.Kill(entireProcessTree: true); } catch { }
            err = ex.GetType().Name + ": " + ex.Message;
            return "";
        }
    }
#endif

    private static string CleanTab(string s) =>
        (s ?? "").Replace('\t', ' ').Replace('\r', ' ').Replace('\n', ' ');

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using MemoryStream ms = new MemoryStream();
            using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
            {
                gz.Write(src, 0, src.Length);
            }
            return ms.ToArray();
        }
        catch { return null; }
    }

    private static Dictionary<string, byte[]> ToBytesMap(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> res = new Dictionary<string, byte[]>(input.Count);
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[] bytes) res[pair.Key] = bytes;
            else if (pair.Value != null) res[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, CultureInfo.InvariantCulture));
        }
        return res;
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def) =>
        args.TryGetValue(key, out byte[] v) && v != null && v.Length > 0 ? Encoding.UTF8.GetString(v) : def;

#if !OS_LINUX
    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def) =>
        int.TryParse(ArgStr(args, key, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out int n) ? n : def;
#endif

    private static void PutStr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, string val)
    {
        string s = val ?? "";
        if (objOut != null) objOut[key] = s;
        if (binOut != null) binOut[key] = Encoding.UTF8.GetBytes(s);
    }

    private static void PutBytes(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, byte[] val)
    {
        byte[] b = val ?? Array.Empty<byte>();
        if (objOut != null) objOut[key] = b;
        if (binOut != null) binOut[key] = b;
    }

    private static void SetErr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string code, string msg)
    {
        PutStr(objOut, binOut, "ok", "0");
        PutStr(objOut, binOut, "error_code", code);
        PutStr(objOut, binOut, "error_message", msg ?? code);
    }
}
