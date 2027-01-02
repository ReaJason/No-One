using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Reflection;
using System.Runtime.InteropServices;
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
                string procBackend = "win-cmd";
                string netBackend = "netstat";
                if (wantProc)
                {
                    string procErr;
                    procText = CollectWinProcs(timeoutMs, out pf, out procBackend, out procErr, ref truncated);
                    if (procErr != null) pw = procErr;
                }
                if (wantNet)
                {
                    nf = "wn";
                    string netErr;
                    string raw = ExecCmd("cmd.exe", "/c netstat -ano", timeoutMs, out netErr);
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
            }
            else
            {
                backend = "unix-cmd";
                if (wantProc)
                {
                    pf = "ps";
                    string err;
                    procText = ExecCmd("/bin/sh", "-c \"ps -axww -o pid=,ppid=,user=,args=\"", timeoutMs, out err);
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

    private static string CollectWinProcs(int timeoutMs, out string pf, out string procBackend, out string err, ref bool truncated)
    {
        err = null;
        string win32Warn;
        string win32Out = CollectWinProcsToolhelp(ref truncated, out win32Warn);
        if (win32Out != null && win32Out.Length > 0)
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
                int curPid = 0;
                try { curPid = Process.GetCurrentProcess().Id; } catch { }
                string curUser = CurrentWinIdentity();
                string curCmd = CleanTab(SafeCurrentCommandLine());
                StringBuilder sb = new StringBuilder();
                if (procs.Length > MaxProcs) truncated = true;
                int limit = procs.Length > MaxProcs ? MaxProcs : procs.Length;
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
        return ExecCmd("cmd.exe", "/c tasklist /FO CSV /NH", timeoutMs, out err);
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

            PROCESSENTRY32W pe = new PROCESSENTRY32W();
            pe.dwSize = (uint)Marshal.SizeOf(typeof(PROCESSENTRY32W));
            if (!Process32FirstW(snap, ref pe)) return null;

            uint curPid = 0;
            try { curPid = (uint)Process.GetCurrentProcess().Id; } catch { }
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
            uint retLen = 0;
            int status = NtQueryInformationProcess(hProc, ProcessCommandLineInfoClass, cmdBuf, (uint)cmdBufSize, out retLen);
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

            UNICODE_STRING us = (UNICODE_STRING)Marshal.PtrToStructure(cmdBuf, typeof(UNICODE_STRING));
            if (us.Length == 0 || us.Buffer == IntPtr.Zero) return "";

            long bufStart = cmdBuf.ToInt64();
            long bufEnd = bufStart + cmdBufSize;
            long strStart = us.Buffer.ToInt64();
            long strEnd = strStart + us.Length;
            if (strStart < bufStart || strEnd > bufEnd) return "";

            int chars = us.Length / 2;
            if (chars <= 0) return "";
            if (chars > MaxCmdlineBytes) chars = MaxCmdlineBytes;
            return TruncateCmd(Marshal.PtrToStringUni(us.Buffer, chars));
        }
        catch { return ""; }
    }

    private static string QueryWinProcessUser(IntPtr hProc, ref IntPtr tokenBuf, ref int tokenBufSize, Dictionary<string, string> sidCache)
    {
        IntPtr hToken = IntPtr.Zero;
        try
        {
            if (!OpenProcessToken(hProc, TokenQuery, out hToken) || hToken == IntPtr.Zero) return "";
            uint needLen = 0;
            bool ok = GetTokenInformation(hToken, TokenUserClass, tokenBuf, (uint)tokenBufSize, out needLen);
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
            string sidKey = HexBytes(sidBytes);
            string cached;
            if (sidCache.TryGetValue(sidKey, out cached)) return cached;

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
            int use;
            bool ok = LookupAccountSidW(null, sidPtr, nameSb, ref nameLen, domSb, ref domLen, out use);
            if (!ok && Marshal.GetLastWin32Error() == ErrorInsufficientBuffer && nameLen <= 1024u && domLen <= 1024u)
            {
                nameSb = new StringBuilder((int)nameLen);
                domSb = new StringBuilder((int)domLen);
                ok = LookupAccountSidW(null, sidPtr, nameSb, ref nameLen, domSb, ref domLen, out use);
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

    private static string HexBytes(byte[] data)
    {
        char[] hex = new char[data.Length * 2];
        const string digits = "0123456789abcdef";
        for (int i = 0; i < data.Length; i++)
        {
            hex[i * 2] = digits[data[i] >> 4];
            hex[i * 2 + 1] = digits[data[i] & 0x0f];
        }
        return new string(hex);
    }

    private static string CollectWinIpGlobal(ref bool truncated)
    {
        try
        {
            IPGlobalProperties props = IPGlobalProperties.GetIPGlobalProperties();
            StringBuilder sb = new StringBuilder();
            int count = 0;
            Dictionary<string, bool> listenSeen = new Dictionary<string, bool>(StringComparer.OrdinalIgnoreCase);

            IPEndPoint[] tcpListeners = props.GetActiveTcpListeners();
            for (int i = 0; i < tcpListeners.Length; i++)
            {
                if (count >= MaxPorts) { truncated = true; return sb.ToString(); }
                IPEndPoint ep = tcpListeners[i];
                string epStr = ep.ToString();
                if (listenSeen.ContainsKey(epStr)) continue;
                listenSeen[epStr] = true;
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

    private static string MapTcpState(TcpState state)
    {
        switch (state)
        {
            case TcpState.Established: return "ESTABLISHED";
            case TcpState.SynSent: return "SYN_SENT";
            case TcpState.SynReceived: return "SYN_RECV";
            case TcpState.FinWait1: return "FIN_WAIT1";
            case TcpState.FinWait2: return "FIN_WAIT2";
            case TcpState.TimeWait: return "TIME_WAIT";
            case TcpState.Closed: return "CLOSED";
            case TcpState.CloseWait: return "CLOSE_WAIT";
            case TcpState.LastAck: return "LAST_ACK";
            case TcpState.Listen: return "LISTENING";
            case TcpState.Closing: return "CLOSING";
            default: return "UNKNOWN";
        }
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
                        string name = "", state = "", ppid = "0", uid = "";
                        string[] lines = st.Split('\n');
                        for (int j = 0; j < lines.Length; j++)
                        {
                            string l = lines[j];
                            if (l.StartsWith("Name:")) name = CleanTab(l.Substring(5).Trim());
                            else if (l.StartsWith("State:")) { string v = l.Substring(6).Trim(); if (v.Length > 0) state = v.Substring(0, 1); }
                            else if (l.StartsWith("PPid:")) ppid = l.Substring(5).Trim();
                            else if (l.StartsWith("Uid:")) { string[] u = SplitWS(l.Substring(4).Trim()); if (u.Length > 0) uid = u[0]; }
                        }
                        if (uid.Length > 0) usedUids[uid] = true;
                        string cmd = ReadCmdline(Path.Combine(dir, "cmdline"), MaxCmdlineBytes);
                        procSb.Append(pid).Append('\t').Append(ppid).Append('\t').Append(uid)
                            .Append('\t').Append(state)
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
