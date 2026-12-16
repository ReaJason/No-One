using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Text;
using System.Threading;

/// <summary>
/// NoOne Process & Port Collector Plugin (sys.proc_net v1.0.0) for .NET Framework 3.5+ / .NET 6-9.
/// Zero external dependencies; targets C# 3.0 / CLR 2.0.
/// </summary>
public sealed class NoOnePlugin
{
    private const int DefTimeoutMs = 8000;
    private const int MaxTimeoutMs = 20000;
    private const int MaxProcs = 2048;
    private const int MaxPorts = 4096;
    private const int MaxCmdChars = 1024 * 1024;
    private const int MaxCmdlineBytes = 4096;
    private const int MaxProcTextChars = 2 * 1024 * 1024;

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOut = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOut != null)
        {
            RunCollect(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            RunCollect(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x50524E54; }

    private static void RunCollect(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string mode = ArgStr(args, "m", "all").Trim().ToLowerInvariant();
        if (mode != "proc" && mode != "net") mode = "all";
        int timeoutMs = Clamp(ArgInt(args, "t", DefTimeoutMs), 1000, MaxTimeoutMs);
        bool wantProc = mode != "net";
        bool wantNet = mode != "proc";

        bool isWin = Path.DirectorySeparatorChar == '\\';
        bool hasProcFs = !isWin && Directory.Exists("/proc/self");
        bool isMac = !isWin && !hasProcFs && Directory.Exists("/System/Library");
        string osTag = isWin ? "windows" : (hasProcFs ? "linux" : (isMac ? "darwin" : "unix"));

        string pf = "", nf = "", backend = "", procText = "", netText = "", uidText = "", pw = "", nw = "";
        bool truncated = false;

        try
        {
            if (hasProcFs)
            {
                backend = "procfs";
                CollectLinuxProc(wantProc, wantNet, out procText, out netText, out uidText, out truncated);
                if (wantProc) pf = "lp";
                if (wantNet) nf = "ln";
            }
            else if (isWin)
            {
                backend = "win-cmd";
                if (wantProc)
                {
                    string procErr;
                    procText = CollectWinProcs(timeoutMs, out pf, out procErr);
                    if (procErr != null) pw = procErr;
                    if (pf == "wm") backend = "dotnet-proc+netstat";
                }
                if (wantNet)
                {
                    nf = "wn";
                    string netErr;
                    string raw = ExecCmd("cmd.exe", "/c netstat -ano", timeoutMs, out netErr);
                    if (netErr != null) nw = netErr;
                    else netText = FilterNetstat(raw);
                }
            }
            else
            {
                backend = "unix-cmd";
                if (wantProc)
                {
                    pf = "ps";
                    string err;
                    procText = ExecCmd("/bin/sh", "-c \"ps -axww -o pid=,ppid=,rss=,user=,args=\"", timeoutMs, out err);
                    if (err != null) pw = err;
                }
                if (wantNet)
                {
                    nf = "lf";
                    string err;
                    netText = ExecCmd("/bin/sh", "-c \"lsof -nP -iTCP -iUDP -F pPnT 2>/dev/null\"", timeoutMs, out err);
                    if (err != null) nw = err;
                }
            }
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

    private static string CollectWinProcs(int timeoutMs, out string pf, out string err)
    {
        err = null;
        try
        {
            Process[] procs = Process.GetProcesses();
            if (procs != null && procs.Length > 0)
            {
                StringBuilder sb = new StringBuilder();
                int limit = procs.Length > MaxProcs ? MaxProcs : procs.Length;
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
        return ExecCmd("cmd.exe", "/c tasklist /FO CSV /NH", timeoutMs, out err);
    }

    private static void CollectLinuxProc(
        bool wantProc, bool wantNet,
        out string procText, out string netText, out string uidText, out bool truncated)
    {
        truncated = false;
        List<string[]> netRows = new List<string[]>();
        Dictionary<string, bool> needInodes = new Dictionary<string, bool>();

        if (wantNet)
        {
            string[,] files = new string[,] {
                { "t", "/proc/net/tcp" }, { "t6", "/proc/net/tcp6" },
                { "u", "/proc/net/udp" }, { "u6", "/proc/net/udp6" }
            };
            for (int f = 0; f < 4; f++)
            {
                string raw = ReadTextFile(files[f, 1], 512 * 1024);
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
                    netRows.Add(new string[] { files[f, 0], cols[1], cols[2], cols[3], ino });
                    if (ino != "0") needInodes[ino] = true;
                }
            }
        }

        PropertyInfo linkTargetProp = null;
        if (needInodes.Count > 0)
        {
            try { linkTargetProp = typeof(FileSystemInfo).GetProperty("LinkTarget"); } catch { }
        }

        Dictionary<string, string> inodeToPid = new Dictionary<string, string>();
        Dictionary<string, bool> usedUids = new Dictionary<string, bool>();
        StringBuilder procSb = new StringBuilder();
        int procCount = 0;

        string[] dirs = new string[0];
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
                            if (l.StartsWith("Name:")) name = CleanTab(l.Substring(5).Trim());
                            else if (l.StartsWith("State:")) { string v = l.Substring(6).Trim(); if (v.Length > 0) state = v.Substring(0, 1); }
                            else if (l.StartsWith("PPid:")) ppid = l.Substring(5).Trim();
                            else if (l.StartsWith("Uid:")) { string[] u = SplitWS(l.Substring(4).Trim()); if (u.Length > 0) uid = u[0]; }
                            else if (l.StartsWith("VmRSS:")) { string[] r = SplitWS(l.Substring(6).Trim()); if (r.Length > 0) rss = r[0]; }
                        }
                        if (uid.Length > 0) usedUids[uid] = true;
                        string cmd = ReadCmdline(Path.Combine(dir, "cmdline"), MaxCmdlineBytes);
                        procSb.Append(pid).Append('\t').Append(ppid).Append('\t').Append(uid)
                            .Append('\t').Append(state).Append('\t').Append(rss)
                            .Append('\t').Append(name).Append('\t').Append(cmd).Append('\n');
                        procCount++;
                    }
                }
                else { truncated = true; }
            }

            if (needInodes.Count > 0 && linkTargetProp != null && inodeToPid.Count < needInodes.Count)
            {
                string fdDir = Path.Combine(dir, "fd");
                string[] fds = null;
                try { fds = Directory.GetFiles(fdDir); } catch { }
                if (fds != null)
                {
                    for (int k = 0; k < fds.Length; k++)
                    {
                        try
                        {
                            FileInfo fi = new FileInfo(fds[k]);
                            string target = linkTargetProp.GetValue(fi, null) as string;
                            if (target == null) continue;
                            int idx = target.IndexOf("socket:[", StringComparison.Ordinal);
                            if (idx < 0) continue;
                            int end = target.IndexOf(']', idx + 8);
                            if (end <= idx + 8) continue;
                            string ino = target.Substring(idx + 8, end - (idx + 8));
                            if (needInodes.ContainsKey(ino) && !inodeToPid.ContainsKey(ino))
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
            string pid;
            if (!inodeToPid.TryGetValue(row[4], out pid)) pid = "0";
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
                    if (cols.Length >= 3 && usedUids.ContainsKey(cols[2]))
                        uidSb.Append(cols[2]).Append('\t').Append(cols[0]).Append('\n');
                }
            }
        }

        procText = procSb.ToString();
        netText = netSb.ToString();
        uidText = uidSb.ToString();
    }

    private static string ExecCmd(string fileName, string arguments, int timeoutMs, out string err)
    {
        err = null;
        Process proc = null;
        try
        {
            ProcessStartInfo psi = new ProcessStartInfo();
            psi.FileName = fileName;
            psi.Arguments = arguments;
            psi.UseShellExecute = false;
            psi.RedirectStandardOutput = true;
            psi.RedirectStandardError = true;
            psi.CreateNoWindow = true;
            proc = new Process();
            proc.StartInfo = psi;
            if (!proc.Start()) { err = "failed to start process"; return ""; }

            string stdout = "";
            string stderr = "";
            Thread outThread = new Thread(delegate()
            {
                try { stdout = ReadStreamCapped(proc.StandardOutput, MaxCmdChars); } catch { }
            });
            Thread errThread = new Thread(delegate()
            {
                try { stderr = ReadStreamCapped(proc.StandardError, 4096); } catch { }
            });
            outThread.IsBackground = true;
            errThread.IsBackground = true;
            outThread.Start();
            errThread.Start();

            if (!proc.WaitForExit(timeoutMs))
            {
                try { proc.Kill(); } catch { }
                outThread.Join(500);
                errThread.Join(500);
                err = "command timed out";
                return "";
            }
            proc.WaitForExit();
            outThread.Join(2000);
            errThread.Join(2000);

            int exitCode = proc.ExitCode;
            if (exitCode != 0)
            {
                bool isEmptyLsof = exitCode == 1 && arguments.IndexOf("lsof", StringComparison.Ordinal) >= 0 && stdout.Length == 0 && stderr.Trim().Length == 0;
                if (!isEmptyLsof)
                {
                    string detail = stderr.Trim();
                    err = detail.Length > 0
                        ? ("command exited with code " + exitCode.ToString(CultureInfo.InvariantCulture) + ": " + detail)
                        : ("command exited with code " + exitCode.ToString(CultureInfo.InvariantCulture));
                    return "";
                }
            }
            return stdout;
        }
        catch (Exception ex)
        {
            if (proc != null) { try { proc.Kill(); } catch { } }
            err = ex.GetType().Name + ": " + ex.Message;
            return "";
        }
        finally
        {
            if (proc != null) { try { proc.Dispose(); } catch { } }
        }
    }

    private static string ReadStreamCapped(StreamReader reader, int maxChars)
    {
        StringBuilder sb = new StringBuilder();
        char[] buf = new char[4096];
        int n;
        while ((n = reader.Read(buf, 0, buf.Length)) > 0)
        {
            if (sb.Length < maxChars)
            {
                int take = Math.Min(n, maxChars - sb.Length);
                sb.Append(buf, 0, take);
            }
        }
        return sb.ToString();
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

    private static string ReadTextFile(string path, int maxBytes)
    {
        try
        {
            using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                byte[] buf = new byte[Math.Min(maxBytes, 4096)];
                using (MemoryStream ms = new MemoryStream())
                {
                    int n;
                    while (ms.Length < maxBytes && (n = fs.Read(buf, 0, Math.Min(buf.Length, maxBytes - (int)ms.Length))) > 0)
                        ms.Write(buf, 0, n);
                    return Encoding.UTF8.GetString(ms.ToArray());
                }
            }
        }
        catch { return ""; }
    }

    private static string ReadCmdline(string path, int maxBytes)
    {
        try
        {
            using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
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
        }
        catch { return ""; }
    }

    private static string[] SplitWS(string s)
    {
        return s.Split(new char[] { ' ', '\t', '\r' }, StringSplitOptions.RemoveEmptyEntries);
    }

    private static string CleanTab(string s)
    {
        return (s ?? "").Replace('\t', ' ').Replace('\r', ' ').Replace('\n', ' ');
    }

    private static bool IsDigits(string s)
    {
        if (string.IsNullOrEmpty(s)) return false;
        for (int i = 0; i < s.Length; i++) { if (s[i] < '0' || s[i] > '9') return false; }
        return true;
    }

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using (MemoryStream ms = new MemoryStream())
            {
                using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
                {
                    gz.Write(src, 0, src.Length);
                }
                return ms.ToArray();
            }
        }
        catch { return null; }
    }

    private static int Clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static Dictionary<string, byte[]> ToBytesMap(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> res = new Dictionary<string, byte[]>();
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[]) res[pair.Key] = (byte[])pair.Value;
            else if (pair.Value != null) res[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, CultureInfo.InvariantCulture));
        }
        return res;
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        byte[] v;
        if (!args.TryGetValue(key, out v) || v == null || v.Length == 0) return def;
        return Encoding.UTF8.GetString(v);
    }

    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def)
    {
        int n;
        return int.TryParse(ArgStr(args, key, "").Trim(), out n) ? n : def;
    }

    private static void PutStr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, string val)
    {
        if (objOut != null) objOut[key] = val ?? "";
        if (binOut != null) binOut[key] = Encoding.UTF8.GetBytes(val ?? "");
    }

    private static void PutBytes(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, byte[] val)
    {
        if (objOut != null) objOut[key] = val ?? new byte[0];
        if (binOut != null) binOut[key] = val ?? new byte[0];
    }

    private static void SetErr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string code, string msg)
    {
        PutStr(objOut, binOut, "ok", "0");
        PutStr(objOut, binOut, "error_code", code);
        PutStr(objOut, binOut, "error_message", msg ?? code);
    }
}
