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
using System.Runtime.InteropServices;
#endif

public sealed class NoOnePlugin
{
    private const int DefTimeoutMs = 8000;
    private const int MaxTimeoutMs = 20000;
    private const int MaxProcs = 2048;
    private const int MaxPorts = 4096;
    private const int MaxCmdlineBytes = 4096;
    private const int MaxProcTextChars = 2 * 1024 * 1024;
#if !OS_LINUX
    private const int MaxCmdChars = 1024 * 1024;
#endif
#if OS_WINDOWS
    private const uint Th32csSnapProcess = 0x00000002u;
    private const uint ProcessQueryLimitedInfo = 0x1000u;
    private const uint TokenQuery = 0x0008u;
    private const int TokenUserClass = 1;
    private const int ProcessCommandLineInfoClass = 60;
    private const int StatusInfoLengthMismatch = unchecked((int)0xC0000004);
    private const int StatusBufferOverflow = unchecked((int)0x80000005);
    private const int StatusBufferTooSmall = unchecked((int)0xC0000023);
    private const int ErrorInsufficientBuffer = 122;

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct PROCESSENTRY32W
    {
        public uint dwSize;
        public uint cntUsage;
        public uint th32ProcessID;
        public IntPtr th32DefaultHeapID;
        public uint th32ModuleID;
        public uint cntThreads;
        public uint th32ParentProcessID;
        public int pcPriClassBase;
        public uint dwFlags;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 260)]
        public string szExeFile;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct UNICODE_STRING
    {
        public ushort Length;
        public ushort MaximumLength;
        public IntPtr Buffer;
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr CreateToolhelp32Snapshot(uint dwFlags, uint th32ProcessID);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool Process32FirstW(IntPtr hSnapshot, ref PROCESSENTRY32W lppe);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool Process32NextW(IntPtr hSnapshot, ref PROCESSENTRY32W lppe);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint dwDesiredAccess, bool bInheritHandle, uint dwProcessId);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr hObject);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool QueryFullProcessImageNameW(IntPtr hProcess, uint dwFlags, StringBuilder lpExeName, ref uint lpdwSize);

    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool OpenProcessToken(IntPtr ProcessHandle, uint DesiredAccess, out IntPtr TokenHandle);

    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool GetTokenInformation(IntPtr TokenHandle, int TokenInformationClass, IntPtr TokenInformation, uint TokenInformationLength, out uint ReturnLength);

    [DllImport("advapi32.dll")]
    private static extern uint GetLengthSid(IntPtr pSid);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool LookupAccountSidW(
        string lpSystemName,
        IntPtr lpSid,
        StringBuilder lpName,
        ref uint cchName,
        StringBuilder lpReferencedDomainName,
        ref uint cchReferencedDomainName,
        out int peUse);

    [DllImport("ntdll.dll")]
    private static extern int NtQueryInformationProcess(
        IntPtr processHandle,
        int processInformationClass,
        IntPtr processInformation,
        uint processInformationLength,
        out uint returnLength);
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
                    procText = ExecCmd(psBin, new string[] { "-axww", "-o", "pid=,ppid=,user=,args=" }, timeoutMs, out string err);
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
            string procBackend = "win-cmd";
            string netBackend = "netstat";
            if (wantProc)
            {
                procText = CollectWinProcs(timeoutMs, out pf, out procBackend, out string procErr, ref truncated);
                if (procErr != null) pw = procErr;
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
                        netBackend = "ipglobal";
                    }
                }
                if (netErr != null) nw = netErr;
            }
            if (wantProc && wantNet)
                backend = procBackend == "win-cmd" && netBackend == "netstat" ? "win-cmd" : (procBackend + "+" + netBackend);
            else if (wantProc)
                backend = procBackend;
            else
                backend = netBackend == "ipglobal" ? "dotnet-ipglobal" : "win-cmd";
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
                        string name = "", state = "", ppid = "0", uid = "";
                        string[] lines = st.Split('\n');
                        for (int j = 0; j < lines.Length; j++)
                        {
                            string l = lines[j];
                            if (l.StartsWith("Name:", StringComparison.Ordinal)) name = CleanTab(l.Substring(5).Trim());
                            else if (l.StartsWith("State:", StringComparison.Ordinal)) { string v = l.Substring(6).Trim(); if (v.Length > 0) state = v.Substring(0, 1); }
                            else if (l.StartsWith("PPid:", StringComparison.Ordinal)) ppid = l.Substring(5).Trim();
                            else if (l.StartsWith("Uid:", StringComparison.Ordinal)) { string[] u = SplitWS(l.Substring(4).Trim()); if (u.Length > 0) uid = u[0]; }
                        }
                        if (uid.Length > 0) usedUids.Add(uid);
                        string cmd = ReadCmdline(Path.Combine(dir, "cmdline"), MaxCmdlineBytes);
                        procSb.Append(pid).Append('\t').Append(ppid).Append('\t').Append(uid)
                            .Append('\t').Append(state)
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
    private static string CollectWinProcs(int timeoutMs, out string pf, out string procBackend, out string err, ref bool truncated)
    {
        err = null;
        string win32Out = CollectWinProcsToolhelp(ref truncated, out string win32Warn);
        if (!string.IsNullOrEmpty(win32Out))
        {
            pf = "wp";
            procBackend = "dotnet-win32";
            err = win32Warn;
            return win32Out;
        }

        try
        {
            Process[] procs = Process.GetProcesses();
            if (procs != null && procs.Length > 0)
            {
                int curPid = Environment.ProcessId;
                string curUser = CurrentWinIdentity();
                string curCmd = CleanTab(SafeCurrentCommandLine());
                StringBuilder sb = new StringBuilder();
                if (procs.Length > MaxProcs) truncated = true;
                int limit = Math.Min(procs.Length, MaxProcs);
                for (int i = 0; i < limit; i++)
                {
                    Process p = procs[i];
                    try
                    {
                        int pid = p.Id;
                        string name = "";
                        try { name = CleanTab(p.ProcessName); } catch { }
                        string user = pid == curPid ? curUser : "";
                        string cmd = pid == curPid ? curCmd : "";
                        sb.Append(pid).Append("\t0\t").Append(user).Append('\t').Append(name).Append('\t').Append(cmd).Append('\n');
                    }
                    catch { }
                    finally { try { p.Dispose(); } catch { } }
                }
                for (int i = limit; i < procs.Length; i++) { try { procs[i].Dispose(); } catch { } }
                pf = "wp";
                procBackend = "dotnet-proc";
                return sb.ToString();
            }
        }
        catch { }

        pf = "wt";
        procBackend = "win-cmd";
        return ExecCmd("tasklist.exe", new string[] { "/FO", "CSV", "/NH" }, timeoutMs, out err);
    }

    private static string CollectWinProcsToolhelp(ref bool truncated, out string warn)
    {
        warn = null;
        IntPtr snap = IntPtr.Zero;
        IntPtr tokenBuf = IntPtr.Zero;
        IntPtr cmdBuf = IntPtr.Zero;
        try
        {
            snap = CreateToolhelp32Snapshot(Th32csSnapProcess, 0);
            if (snap == IntPtr.Zero || snap == new IntPtr(-1)) return null;

            PROCESSENTRY32W pe = new PROCESSENTRY32W { dwSize = (uint)Marshal.SizeOf<PROCESSENTRY32W>() };
            if (!Process32FirstW(snap, ref pe)) return null;

            uint curPid = (uint)Environment.ProcessId;
            string curIdentity = CurrentWinIdentity();
            string curCmd = CleanTab(SafeCurrentCommandLine());

            int tokenBufSize = 512;
            tokenBuf = Marshal.AllocHGlobal(tokenBufSize);
            int cmdBufSize = 4096;
            cmdBuf = Marshal.AllocHGlobal(cmdBufSize);
            StringBuilder pathBuf = new StringBuilder(1024);
            Dictionary<string, string> sidCache = new Dictionary<string, string>(StringComparer.Ordinal);
            StringBuilder sb = new StringBuilder(8192);

            int count = 0;
            int inspectable = 0;
            int restricted = 0;

            do
            {
                if (count >= MaxProcs || sb.Length >= MaxProcTextChars)
                {
                    truncated = true;
                    break;
                }

                uint pid = pe.th32ProcessID;
                uint ppid = pe.th32ParentProcessID;
                string name = CleanTab(pe.szExeFile ?? "");
                if (pid == 0 && name.Length == 0) name = "System Idle Process";

                string user = "";
                string cmd = "";
                if (pid > 0)
                {
                    QueryWinProcessDetails(
                        pid,
                        ref tokenBuf, ref tokenBufSize,
                        ref cmdBuf, ref cmdBufSize,
                        pathBuf, sidCache,
                        out user, out cmd);
                }

                if (pid == curPid && curPid > 0)
                {
                    if (user.Length == 0) user = curIdentity;
                    if (cmd.Length == 0) cmd = curCmd;
                }

                if (pid > 4)
                {
                    inspectable++;
                    if (user.Length == 0 && cmd.Length == 0) restricted++;
                }

                sb.Append(pid).Append('\t').Append(ppid).Append('\t')
                    .Append(CleanTab(user)).Append('\t')
                    .Append(name).Append('\t')
                    .Append(CleanTab(cmd)).Append('\n');
                count++;
            } while (Process32NextW(snap, ref pe));

            if (restricted > 0)
            {
                warn = "partial_proc_details_denied (" + restricted.ToString(CultureInfo.InvariantCulture)
                    + "/" + inspectable.ToString(CultureInfo.InvariantCulture)
                    + " processes restricted under " + (curIdentity.Length > 0 ? curIdentity : "current account") + ")";
            }
            return sb.ToString();
        }
        catch
        {
            return null;
        }
        finally
        {
            if (cmdBuf != IntPtr.Zero) Marshal.FreeHGlobal(cmdBuf);
            if (tokenBuf != IntPtr.Zero) Marshal.FreeHGlobal(tokenBuf);
            if (snap != IntPtr.Zero && snap != new IntPtr(-1)) CloseHandle(snap);
        }
    }

    private static void QueryWinProcessDetails(
        uint pid,
        ref IntPtr tokenBuf, ref int tokenBufSize,
        ref IntPtr cmdBuf, ref int cmdBufSize,
        StringBuilder pathBuf,
        Dictionary<string, string> sidCache,
        out string user, out string cmd)
    {
        user = "";
        cmd = "";
        IntPtr hProc = IntPtr.Zero;
        try
        {
            hProc = OpenProcess(ProcessQueryLimitedInfo, false, pid);
            if (hProc == IntPtr.Zero) return;

            user = QueryWinProcessUser(hProc, ref tokenBuf, ref tokenBufSize, sidCache);
            cmd = QueryWinProcessCmdline(hProc, ref cmdBuf, ref cmdBufSize);
            if (cmd.Length == 0)
                cmd = QueryWinProcessImagePath(hProc, pathBuf);
        }
        catch { }
        finally
        {
            if (hProc != IntPtr.Zero) CloseHandle(hProc);
        }
    }

    private static string QueryWinProcessImagePath(IntPtr hProc, StringBuilder pathBuf)
    {
        try
        {
            pathBuf.Length = 0;
            uint cap = (uint)pathBuf.Capacity;
            if (QueryFullProcessImageNameW(hProc, 0, pathBuf, ref cap) && cap > 0)
                return TruncateCmd(pathBuf.ToString(0, (int)Math.Min(cap, (uint)pathBuf.Length)));
        }
        catch { }
        return "";
    }

    private static string QueryWinProcessCmdline(IntPtr hProc, ref IntPtr cmdBuf, ref int cmdBufSize)
    {
        try
        {
            int status = NtQueryInformationProcess(hProc, ProcessCommandLineInfoClass, cmdBuf, (uint)cmdBufSize, out uint retLen);
            if ((status == StatusInfoLengthMismatch || status == StatusBufferOverflow || status == StatusBufferTooSmall)
                && retLen > (uint)cmdBufSize && retLen <= 32768u)
            {
                IntPtr grown = Marshal.AllocHGlobal((int)retLen);
                Marshal.FreeHGlobal(cmdBuf);
                cmdBuf = grown;
                cmdBufSize = (int)retLen;
                status = NtQueryInformationProcess(hProc, ProcessCommandLineInfoClass, cmdBuf, (uint)cmdBufSize, out retLen);
            }
            if (status != 0) return "";

            UNICODE_STRING us = Marshal.PtrToStructure<UNICODE_STRING>(cmdBuf);
            if (us.Length == 0 || us.Buffer == IntPtr.Zero) return "";

            long bufStart = cmdBuf.ToInt64();
            long bufEnd = bufStart + cmdBufSize;
            long strStart = us.Buffer.ToInt64();
            long strEnd = strStart + us.Length;
            if (strStart < bufStart || strEnd > bufEnd) return "";

            int chars = Math.Min(us.Length / 2, MaxCmdlineBytes);
            return chars > 0 ? TruncateCmd(Marshal.PtrToStringUni(us.Buffer, chars)) : "";
        }
        catch { return ""; }
    }

    private static string QueryWinProcessUser(IntPtr hProc, ref IntPtr tokenBuf, ref int tokenBufSize, Dictionary<string, string> sidCache)
    {
        IntPtr hToken = IntPtr.Zero;
        try
        {
            if (!OpenProcessToken(hProc, TokenQuery, out hToken) || hToken == IntPtr.Zero) return "";
            bool ok = GetTokenInformation(hToken, TokenUserClass, tokenBuf, (uint)tokenBufSize, out uint needLen);
            if (!ok && needLen > (uint)tokenBufSize && needLen <= 65536u)
            {
                IntPtr grown = Marshal.AllocHGlobal((int)needLen);
                Marshal.FreeHGlobal(tokenBuf);
                tokenBuf = grown;
                tokenBufSize = (int)needLen;
                ok = GetTokenInformation(hToken, TokenUserClass, tokenBuf, (uint)tokenBufSize, out needLen);
            }
            if (!ok) return "";

            IntPtr sidPtr = Marshal.ReadIntPtr(tokenBuf);
            if (sidPtr == IntPtr.Zero) return "";
            uint sidLen = GetLengthSid(sidPtr);
            if (sidLen == 0 || sidLen > 128u) return "";

            byte[] sidBytes = new byte[sidLen];
            Marshal.Copy(sidPtr, sidBytes, 0, (int)sidLen);
            string sidKey = Convert.ToHexString(sidBytes);
            if (sidCache.TryGetValue(sidKey, out string cached)) return cached;

            string resolved = ResolveSidName(sidPtr);
            sidCache[sidKey] = resolved;
            return resolved;
        }
        catch { return ""; }
        finally
        {
            if (hToken != IntPtr.Zero) CloseHandle(hToken);
        }
    }

    private static string ResolveSidName(IntPtr sidPtr)
    {
        try
        {
            uint nameLen = 256u;
            uint domLen = 256u;
            StringBuilder nameSb = new StringBuilder((int)nameLen);
            StringBuilder domSb = new StringBuilder((int)domLen);
            bool ok = LookupAccountSidW(null, sidPtr, nameSb, ref nameLen, domSb, ref domLen, out _);
            if (!ok && Marshal.GetLastWin32Error() == ErrorInsufficientBuffer && nameLen <= 1024u && domLen <= 1024u)
            {
                nameSb = new StringBuilder((int)nameLen);
                domSb = new StringBuilder((int)domLen);
                ok = LookupAccountSidW(null, sidPtr, nameSb, ref nameLen, domSb, ref domLen, out _);
            }
            if (!ok) return "";
            string name = nameSb.ToString().Trim();
            string dom = domSb.ToString().Trim();
            if (name.Length == 0) return "";
            return dom.Length > 0 ? (dom + "\\" + name) : name;
        }
        catch { return ""; }
    }

    private static string CurrentWinIdentity()
    {
        try
        {
            string u = Environment.UserName ?? "";
            string d = Environment.UserDomainName ?? "";
            if (u.Length == 0) return "";
            return d.Length > 0 ? (d + "\\" + u) : u;
        }
        catch { return ""; }
    }

    private static string SafeCurrentCommandLine()
    {
        try { return TruncateCmd(Environment.CommandLine ?? ""); }
        catch { return ""; }
    }

    private static string TruncateCmd(string s)
    {
        if (string.IsNullOrEmpty(s)) return "";
        string trimmed = s.Trim();
        return trimmed.Length > MaxCmdlineBytes ? trimmed.Substring(0, MaxCmdlineBytes) : trimmed;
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
