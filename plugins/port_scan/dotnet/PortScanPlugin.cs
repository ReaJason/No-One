using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;

/// <summary>
/// NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for .NET Framework 3.5+ / Mono / .NET 6-9.
/// Zero external dependencies; targets C# 3.0 / CLR 2.0.
/// Uses async Socket.BeginConnect with WaitHandle.WaitAny sliding window for high-concurrency TCP probing.
/// </summary>
public sealed class NoOnePlugin
{
    private const int DefTimeoutMs = 800;
    private const int MaxTimeoutMs = 5000;
    private const int DefConcurrency = 64;
    private const int MaxConcurrency = 64;
    private const int DefDeadlineMs = 15000;
    private const int MaxDeadlineMs = 25000;
    private const int MaxPorts = 1024;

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
            RunScan(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            RunScan(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x5053434E; }

    private static void RunScan(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string ip = ArgStr(args, "ip", "").Trim();
        if (ip.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_ip", "ip is required");
            return;
        }
        int[] ports = ParsePorts(args);
        if (ports == null || ports.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_ports", "ports list is required");
            return;
        }
        if (ports.Length > MaxPorts)
        {
            SetErr(objOut, binOut, "invalid_ports", "too many ports");
            return;
        }

        int timeoutMs = Clamp(ArgInt(args, "t", DefTimeoutMs), 100, MaxTimeoutMs);
        int conc = Clamp(ArgInt(args, "c", DefConcurrency), 1, MaxConcurrency);
        int deadlineMs = Clamp(ArgInt(args, "d", DefDeadlineMs), 500, MaxDeadlineMs);
        if (conc > ports.Length) conc = ports.Length;

        IPAddress addr;
        if (!IPAddress.TryParse(ip, out addr))
        {
            try
            {
                IPAddress[] resolved = Dns.GetHostAddresses(ip);
                if (resolved == null || resolved.Length == 0)
                {
                    SetErr(objOut, binOut, "resolve_failed", "no addresses resolved");
                    return;
                }
                addr = resolved[0];
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "resolve_failed", ex.Message);
                return;
            }
        }

        Socket[] sockets = new Socket[conc];
        IAsyncResult[] results = new IAsyncResult[conc];
        int[] slotPorts = new int[conc];
        long[] slotExp = new long[conc];
        List<int> open = new List<int>();
        int activeCount = 0;
        int nextIdx = 0;
        int checkedCount = 0;

        try
        {
            while (nextIdx < ports.Length || activeCount > 0)
            {
                long nowMs = sw.ElapsedMilliseconds;
                if (nowMs >= deadlineMs) break;

                for (int i = 0; i < conc && nextIdx < ports.Length; i++)
                {
                    if (sockets[i] != null) continue;
                    nowMs = sw.ElapsedMilliseconds;
                    if (nowMs >= deadlineMs) break;
                    int port = ports[nextIdx++];
                    Socket s = null;
                    try
                    {
                        s = new Socket(addr.AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                        IAsyncResult ar = s.BeginConnect(new IPEndPoint(addr, port), null, null);
                        if (ar.IsCompleted)
                        {
                            try { s.EndConnect(ar); open.Add(port); }
                            catch { }
                            finally { CloseQuietly(s); checkedCount++; }
                        }
                        else
                        {
                            sockets[i] = s;
                            results[i] = ar;
                            slotPorts[i] = port;
                            long exp = nowMs + timeoutMs;
                            slotExp[i] = exp > deadlineMs ? deadlineMs : exp;
                            activeCount++;
                        }
                    }
                    catch
                    {
                        CloseQuietly(s);
                        checkedCount++;
                    }
                }

                if (activeCount == 0) break;

                nowMs = sw.ElapsedMilliseconds;
                long waitMs = deadlineMs - nowMs;
                if (waitMs <= 0) break;
                WaitHandle[] handles = new WaitHandle[activeCount];
                int hIdx = 0;
                for (int i = 0; i < conc; i++)
                {
                    if (sockets[i] == null) continue;
                    long rem = slotExp[i] - nowMs;
                    if (rem < waitMs) waitMs = rem;
                    handles[hIdx++] = results[i].AsyncWaitHandle;
                }
                if (waitMs > 50) waitMs = 50;
                if (waitMs > 0)
                {
                    try { WaitHandle.WaitAny(handles, (int)waitMs); }
                    catch { Thread.Sleep(5); }
                }

                nowMs = sw.ElapsedMilliseconds;
                for (int i = 0; i < conc; i++)
                {
                    if (sockets[i] == null) continue;
                    if (results[i].IsCompleted)
                    {
                        try { sockets[i].EndConnect(results[i]); open.Add(slotPorts[i]); }
                        catch { }
                        finally
                        {
                            CloseQuietly(sockets[i]);
                            sockets[i] = null;
                            results[i] = null;
                            activeCount--;
                            checkedCount++;
                        }
                    }
                    else if (nowMs >= slotExp[i])
                    {
                        CloseQuietly(sockets[i]);
                        sockets[i] = null;
                        results[i] = null;
                        activeCount--;
                        checkedCount++;
                    }
                }
            }
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "scan_failed", ex.GetType().Name + ": " + ex.Message);
            return;
        }
        finally
        {
            for (int i = 0; i < conc; i++)
            {
                if (sockets[i] != null)
                {
                    CloseQuietly(sockets[i]);
                    sockets[i] = null;
                }
            }
        }

        byte[] packed = new byte[open.Count * 2];
        for (int i = 0; i < open.Count; i++)
        {
            int p = open[i];
            packed[i * 2] = (byte)((p >> 8) & 0xff);
            packed[i * 2 + 1] = (byte)(p & 0xff);
        }

        PutStr(objOut, binOut, "ok", "1");
        PutBytes(objOut, binOut, "o", packed);
        PutStr(objOut, binOut, "n", checkedCount.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "ms", sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "b", "socket");

        bool enhanced = "1".Equals(ArgStr(args, "gb", "")) || "1".Equals(ArgStr(args, "fp", "")) || "1".Equals(ArgStr(args, "ud", ""));
        if (!enhanced) return;
        RunEnhancement(args, objOut, binOut, ip, addr, open);
    }

    private static void RunEnhancement(Dictionary<string, byte[]> args, Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string ip, IPAddress addr, List<int> openRaw)
    {
        bool grabBanners = "1".Equals(ArgStr(args, "gb", ""));
        bool wantFingerprint = "1".Equals(ArgStr(args, "fp", ""));
        bool udpEnabled = "1".Equals(ArgStr(args, "ud", ""));
        int bannerTimeout = Clamp(ArgInt(args, "bt", 1200), 100, 5000);
        int bannerMaxBytes = Clamp(ArgInt(args, "bb", 2048), 64, 8192);
        int udpTimeout = Clamp(ArgInt(args, "ut", 1500), 100, 10000);
        int udpMaxBytes = Clamp(ArgInt(args, "um", 4096), 64, 65536);
        int budgetMs = Clamp(ArgInt(args, "eh", 6000), 300, 15000);
        long deadline = NowMs() + budgetMs;

        List<int> openPorts = new List<int>(openRaw);
        openPorts.Sort();
        List<int> uniquePorts = new List<int>();
        for (int i = 0; i < openPorts.Count; i++)
        {
            if (i == 0 || openPorts[i] != openPorts[i - 1]) uniquePorts.Add(openPorts[i]);
        }

        List<int> udpPorts = ParsePackedPorts(ArgBytes(args, "up"));
        byte[] udpPayload = new byte[0];
        if (udpEnabled)
        {
            string uh = ArgStr(args, "uh", "");
            try { udpPayload = HexDecode(uh); }
            catch (Exception)
            {
                SetErr(objOut, binOut, "invalid_udp_payload", "udp payload hex is invalid");
                return;
            }
        }

        StringBuilder bn = new StringBuilder();
        StringBuilder fps = new StringBuilder();
        StringBuilder ur = new StringBuilder();
        byte[][] rawByPort = new byte[uniquePorts.Count][];
        string[] bannerByPort = new string[uniquePorts.Count];
        bool[] captured = new bool[uniquePorts.Count];

        if (grabBanners || wantFingerprint)
        {
            for (int i = 0; i < uniquePorts.Count; i++)
            {
                int port = uniquePorts[i];
                long rem = deadline - NowMs();
                if (rem < 20)
                {
                    if (grabBanners)
                    {
                        if (bn.Length > 0) bn.Append(',');
                        bn.Append("{\"port\":").Append(port).Append(",\"banner\":\"\",\"bytes_read\":0,\"duration_ms\":0,\"error_code\":\"budget_exhausted\",\"error_message\":\"enhanced scan budget exhausted before banner capture\"}");
                    }
                    continue;
                }
                int to = (int)Math.Max(50, Math.Min((long)bannerTimeout, rem));
                byte[] raw;
                int bytesRead;
                long duration;
                string ec;
                string em;
                string bannerText = CaptureBanner(addr, port, to, bannerMaxBytes, out raw, out bytesRead, out duration, out ec, out em);
                rawByPort[i] = raw;
                bannerByPort[i] = bannerText;
                captured[i] = true;
                if (grabBanners)
                {
                    if (bn.Length > 0) bn.Append(',');
                    bn.Append("{\"port\":").Append(port).Append(",\"banner\":");
                    AppendJsonString(bn, bannerText);
                    if (raw.Length > 0)
                    {
                        bn.Append(",\"raw_hex\":");
                        AppendJsonString(bn, HexEncode(raw));
                    }
                    bn.Append(",\"bytes_read\":").Append(bytesRead);
                    bn.Append(",\"duration_ms\":").Append(duration);
                    if (ec.Length > 0)
                    {
                        bn.Append(",\"error_code\":"); AppendJsonString(bn, ec);
                        bn.Append(",\"error_message\":"); AppendJsonString(bn, em);
                    }
                    bn.Append('}');
                }
            }
        }
        if (wantFingerprint)
        {
            for (int i = 0; i < uniquePorts.Count; i++)
            {
                byte[] raw = captured[i] && rawByPort[i] != null ? rawByPort[i] : new byte[0];
                string banner = captured[i] && bannerByPort[i] != null ? bannerByPort[i] : "";
                string[] info = AnalyzeFingerprint(uniquePorts[i], raw, banner);
                if (fps.Length > 0) fps.Append(',');
                fps.Append("{\"port\":").Append(uniquePorts[i]);
                fps.Append(",\"service\":"); AppendJsonString(fps, info[0]);
                if (info[1].Length > 0) { fps.Append(",\"product\":"); AppendJsonString(fps, info[1]); }
                if (info[2].Length > 0) { fps.Append(",\"version\":"); AppendJsonString(fps, info[2]); }
                fps.Append(",\"confidence\":"); AppendJsonString(fps, info[3]);
                fps.Append(",\"evidence\":[");
                string[] evs = info[4].Split(new string[] { "\u001f" }, StringSplitOptions.None);
                for (int e = 0; e < evs.Length; e++)
                {
                    if (e > 0) fps.Append(',');
                    AppendJsonString(fps, evs[e]);
                }
                fps.Append("]}");
            }
        }
        List<int> responded = new List<int>();
        if (udpEnabled && udpPorts.Count > 0)
        {
            for (int i = 0; i < udpPorts.Count; i++)
            {
                int port = udpPorts[i];
                long rem = deadline - NowMs();
                if (ur.Length > 0) ur.Append(',');
                if (rem < 20)
                {
                    ur.Append("{\"host\":"); AppendJsonString(ur, ip);
                    ur.Append(",\"port\":").Append(port).Append(",\"status\":\"error\",\"sent_hex\":");
                    AppendJsonString(ur, HexEncode(udpPayload));
                    ur.Append(",\"sent_bytes\":").Append(udpPayload.Length).Append(",\"response_bytes\":0,\"service\":");
                    AppendJsonString(ur, UdpService(port));
                    ur.Append(",\"duration_ms\":0,\"error_code\":\"budget_exhausted\",\"error_message\":\"enhanced scan budget exhausted before UDP probe\"}");
                    continue;
                }
                int to = (int)Math.Max(50, Math.Min((long)udpTimeout, rem));
                Stopwatch usw = Stopwatch.StartNew();
                byte[] data; string source; string uec; string uem;
                string status = UdpExchange(addr, port, udpPayload, to, out data, out source, out uec, out uem);
                long udur = usw.ElapsedMilliseconds;
                if (status == "responded" && data.Length > udpMaxBytes)
                {
                    byte[] trimmed = new byte[udpMaxBytes];
                    Buffer.BlockCopy(data, 0, trimmed, 0, udpMaxBytes);
                    data = trimmed;
                }
                ur.Append("{\"host\":"); AppendJsonString(ur, ip);
                ur.Append(",\"port\":").Append(port);
                ur.Append(",\"status\":"); AppendJsonString(ur, status);
                ur.Append(",\"sent_hex\":"); AppendJsonString(ur, HexEncode(udpPayload));
                ur.Append(",\"sent_bytes\":").Append(udpPayload.Length);
                if (status == "responded")
                {
                    responded.Add(port);
                    ur.Append(",\"response_hex\":"); AppendJsonString(ur, HexEncode(data));
                    ur.Append(",\"response_base64\":"); AppendJsonString(ur, Convert.ToBase64String(data));
                    ur.Append(",\"response_text\":"); AppendJsonString(ur, Encoding.UTF8.GetString(data));
                    ur.Append(",\"response_bytes\":").Append(data.Length);
                    if (source.Length > 0) { ur.Append(",\"source\":"); AppendJsonString(ur, source); }
                }
                else if (status == "no_response")
                {
                    ur.Append(",\"response_bytes\":0,\"error_code\":\"timeout\",\"error_message\":\"no UDP response received before timeout\"");
                }
                else
                {
                    ur.Append(",\"response_bytes\":0,\"error_code\":"); AppendJsonString(ur, uec.Length > 0 ? uec : "udp_error");
                    ur.Append(",\"error_message\":"); AppendJsonString(ur, uem);
                }
                ur.Append(",\"service\":"); AppendJsonString(ur, UdpService(port));
                ur.Append(",\"duration_ms\":").Append(udur).Append('}');
            }
        }
        PutStr(objOut, binOut, "bn", "[" + bn.ToString() + "]");
        PutStr(objOut, binOut, "fp", "[" + fps.ToString() + "]");
        PutStr(objOut, binOut, "ur", "[" + ur.ToString() + "]");
        byte[] uPacked = new byte[responded.Count * 2];
        for (int i = 0; i < responded.Count; i++)
        {
            uPacked[i * 2] = (byte)((responded[i] >> 8) & 0xff);
            uPacked[i * 2 + 1] = (byte)(responded[i] & 0xff);
        }
        PutBytes(objOut, binOut, "u", uPacked);
    }

    private static long NowMs() { return DateTime.UtcNow.Ticks / 10000; }

    private static byte[] ArgBytes(Dictionary<string, byte[]> args, string key)
    {
        byte[] v;
        if (!args.TryGetValue(key, out v) || v == null) return new byte[0];
        return v;
    }

    private static List<int> ParsePackedPorts(byte[] raw)
    {
        List<int> list = new List<int>();
        if (raw == null || raw.Length < 2 || (raw.Length & 1) != 0) return list;
        for (int i = 0; i < raw.Length / 2; i++)
        {
            int p = ((raw[i * 2] & 0xff) << 8) | (raw[i * 2 + 1] & 0xff);
            if (p >= 1 && p <= 65535 && !list.Contains(p)) list.Add(p);
        }
        list.Sort();
        return list;
    }

    private static string CaptureBanner(IPAddress addr, int port, int timeoutMs, int maxBytes, out byte[] raw, out int bytesRead, out long durationMs, out string errorCode, out string errorMessage)
    {
        Stopwatch bsw = Stopwatch.StartNew();
        bytesRead = 0; errorCode = ""; errorMessage = "";
        MemoryStream ms = new MemoryStream();
        Socket sock = null;
        try
        {
            sock = new Socket(addr.AddressFamily, SocketType.Stream, ProtocolType.Tcp);
            IAsyncResult ar = sock.BeginConnect(new IPEndPoint(addr, port), null, null);
            if (!ar.AsyncWaitHandle.WaitOne(timeoutMs, false))
            {
                try { sock.Close(); } catch (Exception) { }
                throw new TimeoutException("connect timed out");
            }
            sock.EndConnect(ar);
            sock.NoDelay = true;
            byte[] probe = BannerProbe(port);
            if (probe.Length > 0) sock.Send(probe);
            long deadline = NowMs() + timeoutMs;
            bool timedOut = false;
            byte[] buf = new byte[4096];
            while (ms.Length < maxBytes)
            {
                int rem = (int)(deadline - NowMs());
                if (rem <= 0) { timedOut = true; break; }
                sock.ReceiveTimeout = Math.Min(rem, 60000);
                int want = (int)Math.Min(buf.Length, maxBytes - ms.Length);
                int r;
                try { r = sock.Receive(buf, 0, want, SocketFlags.None); }
                catch (SocketException se)
                {
                    if (se.SocketErrorCode == SocketError.TimedOut) { timedOut = true; break; }
                    break;
                }
                if (r <= 0) break;
                ms.Write(buf, 0, r);
                if (r < want) break;
            }
            if (ms.Length == 0)
            {
                errorCode = timedOut ? "banner_timeout" : "banner_empty";
                errorMessage = timedOut ? "banner capture timed out" : "connection closed without banner data";
            }
        }
        catch (Exception ex)
        {
            errorCode = "banner_connect_failed";
            errorMessage = ex.GetType().Name + ": " + ex.Message;
        }
        finally
        {
            if (sock != null) { try { sock.Close(); } catch (Exception) { } }
            durationMs = bsw.ElapsedMilliseconds;
        }
        raw = ms.ToArray();
        bytesRead = raw.Length;
        return Encoding.UTF8.GetString(raw);
    }

    private static string UdpExchange(IPAddress addr, int port, byte[] payload, int timeoutMs, out byte[] data, out string source, out string errorCode, out string errorMessage)
    {
        data = new byte[0]; source = ""; errorCode = ""; errorMessage = "";
        UdpClient client = null;
        try
        {
            client = new UdpClient(addr.AddressFamily);
            client.Client.SendTimeout = timeoutMs;
            client.Client.ReceiveTimeout = timeoutMs;
            client.Connect(addr, port);
            client.Send(payload, payload.Length);
            IPEndPoint remote = new IPEndPoint(addr.AddressFamily == AddressFamily.InterNetworkV6 ? IPAddress.IPv6Any : IPAddress.Any, 0);
            byte[] recv = client.Receive(ref remote);
            data = recv;
            source = remote.Address.ToString() + ":" + remote.Port.ToString(CultureInfo.InvariantCulture);
            return "responded";
        }
        catch (SocketException se)
        {
            if (se.SocketErrorCode == SocketError.ConnectionReset || se.SocketErrorCode == SocketError.ConnectionRefused)
            {
                errorCode = "port_unreachable"; errorMessage = se.Message; return "error";
            }
            if (se.SocketErrorCode == SocketError.TimedOut)
            {
                errorCode = "timeout"; errorMessage = "no UDP response received before timeout"; return "no_response";
            }
            if (se.SocketErrorCode == SocketError.AccessDenied)
            {
                errorCode = "net_disabled"; errorMessage = se.Message; return "error";
            }
            errorCode = "udp_error"; errorMessage = se.Message; return "error";
        }
        catch (Exception ex)
        {
            errorCode = "udp_error"; errorMessage = ex.Message; return "error";
        }
        finally
        {
            if (client != null) { try { client.Close(); } catch (Exception) { } }
        }
    }

    private static byte[] BannerProbe(int port)
    {
        if (port == 80 || port == 8000 || port == 8008 || port == 8080 || port == 8081 || port == 8888)
            return Latin1("HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: NetRecon/1.0\r\nConnection: close\r\n\r\n");
        if (port == 6379) return Latin1("PING\r\n");
        if (port == 11211) return Latin1("version\r\n");
        return new byte[0];
    }

    private static byte[] Latin1(string s)
    {
        byte[] b = new byte[s.Length];
        for (int i = 0; i < s.Length; i++) b[i] = (byte)(s[i] & 0xff);
        return b;
    }

    private static string ServiceForPort(int port)
    {
        switch (port)
        {
            case 21: return "ftp";
            case 22: return "ssh";
            case 23: return "telnet";
            case 25: return "smtp";
            case 53: return "dns";
            case 80: case 8000: case 8008: case 8080: case 8081: case 8888: return "http";
            case 110: return "pop3";
            case 111: return "rpcbind";
            case 135: return "msrpc";
            case 139: return "netbios-ssn";
            case 143: return "imap";
            case 443: case 8443: return "https";
            case 445: return "smb";
            case 1433: return "mssql";
            case 1521: return "oracle";
            case 2049: return "nfs";
            case 2375: return "docker";
            case 3306: return "mysql";
            case 3389: return "rdp";
            case 5432: return "postgres";
            case 5900: return "vnc";
            case 6379: return "redis";
            case 9200: return "elasticsearch";
            case 11211: return "memcached";
            case 27017: return "mongodb";
            default: return "unknown";
        }
    }

    private static string UdpService(int port)
    {
        switch (port)
        {
            case 53: return "domain";
            case 67: case 68: return "dhcp";
            case 69: return "tftp";
            case 111: return "rpcbind";
            case 123: return "ntp";
            case 137: return "netbios-ns";
            case 138: return "netbios-dgm";
            case 161: return "snmp";
            case 162: return "snmptrap";
            case 500: return "isakmp";
            case 514: return "syslog";
            case 1900: return "ssdp";
            case 5353: return "mdns";
            case 5355: return "llmnr";
            case 11211: return "memcache";
            case 27017: return "mongodb";
            default: return "";
        }
    }

    private static string FirstLine(string banner)
    {
        if (banner == null) return "";
        int idx = banner.IndexOf('\n');
        string line = idx >= 0 ? banner.Substring(0, idx) : banner;
        return line.TrimEnd('\r', '\n');
    }

    private static string LowerAscii(string s)
    {
        if (s == null) return "";
        StringBuilder sb = new StringBuilder(s.Length);
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c >= 'A' && c <= 'Z') sb.Append((char)(c + 32)); else sb.Append(c);
        }
        return sb.ToString();
    }

    private static string HeaderValue(string banner, string lowerHeader)
    {
        string[] lines = banner.Split('\n');
        for (int i = 0; i < lines.Length; i++)
        {
            string line = lines[i].TrimEnd('\r');
            if (LowerAscii(line).StartsWith(lowerHeader)) return line.Substring(lowerHeader.Length).Trim();
        }
        return "";
    }

    private static string[] AnalyzeFingerprint(int port, byte[] raw, string banner)
    {
        string service = "unknown"; string product = ""; string version = ""; string confidence = "low"; string evidence = "";
        string first = FirstLine(banner);
        string head = banner.Length > 2048 ? banner.Substring(0, 2048) : banner;
        string headLow = LowerAscii(head);
        if (banner.StartsWith("SSH-"))
        {
            service = "ssh"; confidence = "high";
            int firstDash = first.IndexOf('-');
            int secondDash = firstDash >= 0 ? first.IndexOf('-', firstDash + 1) : -1;
            string sw = secondDash >= 0 ? first.Substring(secondDash + 1) : "";
            int wsp = sw.IndexOf(' '); if (wsp >= 0) sw = sw.Substring(0, wsp);
            int sep = sw.IndexOf('_'); if (sep < 0) sep = sw.IndexOf('/'); if (sep < 0) sep = sw.IndexOf('-');
            if (sep > 0 && sep + 1 < sw.Length && sw[sep + 1] >= '0' && sw[sep + 1] <= '9') {
                product = sw.Substring(0, sep); version = sw.Substring(sep + 1);
            } else if (sw.Length > 0) { product = sw; }
            evidence = first;
        }
        else if (head.IndexOf("HTTP/", StringComparison.Ordinal) >= 0 || headLow.IndexOf("server:", StringComparison.OrdinalIgnoreCase) >= 0)
        {
            service = (port == 443 || port == 8443) ? "https" : "http"; confidence = "high";
            string server = HeaderValue(banner, "server:");
            StringBuilder ev = new StringBuilder();
            if (server.Length > 0) {
                string[] st = server.Trim().Split(new char[] { ' ', '\t' }, StringSplitOptions.RemoveEmptyEntries);
                string token = st.Length > 0 ? st[0] : server;
                int slash = token.IndexOf('/');
                if (slash > 0) { product = token.Substring(0, slash); version = token.Substring(slash + 1); }
                else { product = token; }
                ev.Append("Server: ").Append(server.Replace('\n', ' ').Replace('\r', ' '));
            }
            int ti = headLow.IndexOf("<title>", StringComparison.Ordinal);
            if (ti >= 0)
            {
                int te = headLow.IndexOf("</title>", ti + 7, StringComparison.Ordinal);
                if (te > ti + 7)
                {
                    string title = head.Substring(ti + 7, te - ti - 7).Trim().Replace('\n', ' ').Replace('\r', ' ');
                    if (title.Length > 0) { if (ev.Length > 0) ev.Append('\u001f'); ev.Append("title: ").Append(title); }
                }
            }
            if (ev.Length == 0) ev.Append(first);
            evidence = ev.ToString();
        }
        else
        {
            string[][] ftpProds = new string[][] {
                new string[] { "vsftpd", "vsFTPd" }, new string[] { "proftpd", "ProFTPD" }, new string[] { "filezilla", "FileZilla" },
                new string[] { "pure-ftpd", "Pure-FTPd" }, new string[] { "microsoft ftp", "Microsoft FTP" }
            };
            bool matched = false;
            for (int i = 0; i < ftpProds.Length; i++)
            {
                if (headLow.IndexOf(ftpProds[i][0], StringComparison.Ordinal) >= 0)
                { service = "ftp"; product = ftpProds[i][1]; confidence = "high"; evidence = first; matched = true; break; }
            }
            if (!matched && head.StartsWith("220") && (headLow.IndexOf("ftp", StringComparison.Ordinal) >= 0 || port == 21))
            { service = "ftp"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched)
            {
                string[][] smtpProds = new string[][] {
                    new string[] { "postfix", "Postfix" }, new string[] { "exim", "Exim" }, new string[] { "sendmail", "Sendmail" },
                    new string[] { "microsoft esmtp", "Microsoft ESMTP" }, new string[] { "exchange", "Exchange" }
                };
                for (int i = 0; i < smtpProds.Length; i++)
                {
                    if (headLow.IndexOf(smtpProds[i][0], StringComparison.Ordinal) >= 0)
                    { service = "smtp"; product = smtpProds[i][1]; confidence = "high"; evidence = first; matched = true; break; }
                }
            }
            if (!matched && head.StartsWith("220") && (headLow.IndexOf("smtp", StringComparison.Ordinal) >= 0 || headLow.IndexOf("esmtp", StringComparison.Ordinal) >= 0 || port == 25))
            { service = "smtp"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched && head.StartsWith("+OK") && port == 110) { service = "pop3"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched && head.StartsWith("* OK") && port == 143) { service = "imap"; confidence = "medium"; evidence = first; matched = true; }
            if (!matched && (headLow.IndexOf("+pong", StringComparison.Ordinal) >= 0 || headLow.IndexOf("-noauth", StringComparison.Ordinal) >= 0 || (port == 6379 && headLow.IndexOf("redis", StringComparison.Ordinal) >= 0)))
            {
                service = "redis"; product = "Redis"; confidence = "high"; evidence = first; matched = true;
                int rv = headLow.IndexOf("redis_version:", StringComparison.Ordinal);
                if (rv >= 0) {
                    int end = rv + 14;
                    while (end < head.Length) { char c = head[end]; if (c == ' ' || c == '\r' || c == '\n' || c == '\t') break; end++; }
                    if (end > rv + 14) version = head.Substring(rv + 14, end - rv - 14);
                }
            }
            if (!matched && (headLow.StartsWith("version ", StringComparison.Ordinal) || headLow.StartsWith("stat version ", StringComparison.Ordinal)))
            {
                service = "memcached"; product = "Memcached"; confidence = "high"; evidence = first; matched = true;
                string firstLow = LowerAscii(first);
                int vp = firstLow.IndexOf("version ", StringComparison.Ordinal);
                if (vp >= 0) { string rest = first.Substring(vp + 8).Trim(); int sp2 = rest.IndexOf(' '); version = sp2 >= 0 ? rest.Substring(0, sp2) : rest; }
            }
            if (!matched && head.StartsWith("RFB "))
            { service = "vnc"; product = "VNC"; string[] rp = first.Split(' '); if (rp.Length >= 2) version = rp[1]; confidence = "high"; evidence = first; matched = true; }
            if (!matched && raw.Length >= 5 && raw[4] == 0x0a)
            {
                int end = 5;
                while (end < raw.Length && raw[end] != 0 && end < 128) end++;
                if (end > 5)
                {
                    service = "mysql"; product = "MySQL";
                    StringBuilder vb = new StringBuilder();
                    for (int j = 5; j < end; j++) vb.Append((char)raw[j]);
                    version = vb.ToString(); confidence = "high"; evidence = "mysql_handshake_version=" + version; matched = true;
                }
            }
            if (!matched && raw.Length >= 4 && raw[0] == 0xfe && raw[1] == (byte)'S' && raw[2] == (byte)'M' && raw[3] == (byte)'B')
            { service = "smb"; product = "Microsoft SMB2"; confidence = "high"; evidence = "SMB2 negotiate response"; matched = true; }
            if (!matched && raw.Length >= 4 && raw[0] == 0xff && raw[1] == (byte)'S' && raw[2] == (byte)'M' && raw[3] == (byte)'B')
            { service = "smb"; product = "Microsoft SMB1"; confidence = "high"; evidence = "SMB1 response"; matched = true; }
            if (!matched && raw.Length >= 4 && raw[0] == 0x03 && raw[1] == 0 && raw[2] == 0)
            { service = "rdp"; product = "Microsoft RDP"; confidence = "medium"; evidence = "TPKT/X.224 header"; matched = true; }
            if (!matched && raw.Length >= 2 && raw[0] == 0x16 && raw[1] == 0x03)
            { service = "tls"; product = "TLS"; confidence = "medium"; evidence = "TLS record header 16 03"; matched = true; }
            if (!matched)
            {
                service = ServiceForPort(port);
                evidence = first.Length > 0 ? first : "open_port";
            }
        }
        return new string[] { service, product, version, confidence, evidence };
    }

    private static void AppendJsonString(StringBuilder sb, string s)
    {
        sb.Append('"');
        if (s != null)
        {
            for (int i = 0; i < s.Length; i++)
            {
                char c = s[i];
                if (c == '"') sb.Append("\\\"");
                else if (c == '\\') sb.Append("\\\\");
                else if (c == '\n') sb.Append("\\n");
                else if (c == '\r') sb.Append("\\r");
                else if (c == '\t') sb.Append("\\t");
                else if (c == '\b') sb.Append("\\b");
                else if (c == '\f') sb.Append("\\f");
                else if (c < 0x20 || c > 0x7e)
                {
                    sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                }
                else sb.Append(c);
            }
        }
        sb.Append('"');
    }

    private static string HexEncode(byte[] b)
    {
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static byte[] HexDecode(string s)
    {
        StringBuilder cleaned = new StringBuilder(s == null ? 0 : s.Length);
        if (s != null)
        {
            for (int ci = 0; ci < s.Length; ci++)
            {
                char c = s[ci];
                if (c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v') continue;
                cleaned.Append(c);
            }
        }
        string t = cleaned.ToString();
        if ((t.Length & 1) != 0) throw new ArgumentException("odd hex length");
        byte[] outBytes = new byte[t.Length / 2];
        for (int i = 0; i < outBytes.Length; i++)
        {
            int hi = HexValue(t[i * 2]);
            int lo = HexValue(t[i * 2 + 1]);
            if (hi < 0 || lo < 0) throw new ArgumentException("invalid hex character");
            outBytes[i] = (byte)((hi << 4) | lo);
        }
        return outBytes;
    }

    private static int HexValue(char c)
    {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static int[] ParsePorts(Dictionary<string, byte[]> args)
    {
        byte[] raw;
        if (args.TryGetValue("p", out raw) && raw != null && raw.Length >= 2 && (raw.Length & 1) == 0)
        {
            int count = raw.Length / 2;
            List<int> list = new List<int>(count);
            for (int i = 0; i < count; i++)
            {
                int p = (raw[i * 2] << 8) | raw[i * 2 + 1];
                if (p >= 1 && p <= 65535) list.Add(p);
            }
            return list.ToArray();
        }
        string csv = ArgStr(args, "ports", "").Trim();
        if (csv.Length == 0) return null;
        string[] parts = csv.Split(new char[] { ',', ' ', '\t', '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        List<int> parsed = new List<int>(parts.Length);
        for (int i = 0; i < parts.Length; i++)
        {
            int p;
            if (int.TryParse(parts[i], out p) && p >= 1 && p <= 65535) parsed.Add(p);
        }
        return parsed.ToArray();
    }

    private static void CloseQuietly(Socket s)
    {
        if (s != null) { try { s.Close(); } catch { } }
    }

    private static int Clamp(int v, int lo, int hi)
    {
        return v < lo ? lo : (v > hi ? hi : v);
    }

    internal static string BridgeRun(string action, string argsJson)
    {
        if (action != "_port_scan_enhance")
        {
            return "ok=0\nerror_code=invalid_action\nerror_message=unsupported action";
        }
        Dictionary<string, string> map = ParseFlatJsonObject(argsJson);
        if (map == null)
        {
            return "ok=0\nerror_code=invalid_args\nerror_message=args must be a JSON object";
        }
        string host = MapValue(map, "h", "").Trim();
        if (host.Length == 0)
        {
            return "ok=0\nerror_code=invalid_args\nerror_message=host is required";
        }
        IPAddress addr;
        if (!IPAddress.TryParse(host, out addr))
        {
            try
            {
                IPAddress[] resolved = Dns.GetHostAddresses(host);
                addr = resolved != null && resolved.Length > 0 ? resolved[0] : null;
            }
            catch (Exception ex)
            {
                return "ok=0\nerror_code=resolve_failed\nerror_message=" + SafeLine(ex.Message);
            }
            if (addr == null)
            {
                return "ok=0\nerror_code=resolve_failed\nerror_message=no addresses resolved";
            }
        }
        Dictionary<string, byte[]> args = new Dictionary<string, byte[]>();
        PutMapArg(args, map, "gb", "0");
        PutMapArg(args, map, "fp", "0");
        PutMapArg(args, map, "ud", "0");
        PutMapArg(args, map, "bt", "1200");
        PutMapArg(args, map, "bb", "2048");
        PutMapArg(args, map, "eh", "6000");
        PutMapArg(args, map, "ut", "1500");
        PutMapArg(args, map, "um", "4096");
        PutMapArg(args, map, "uh", "");
        args["up"] = PackCsvPorts(MapValue(map, "up", ""));
        List<int> openPorts = ParseCsvPorts(MapValue(map, "op", ""));
        Dictionary<string, object> objOut = new Dictionary<string, object>();
        Dictionary<string, byte[]> binOut = new Dictionary<string, byte[]>();
        PutStr(objOut, binOut, "ok", "1");
        RunEnhancement(args, objOut, binOut, host, addr, openPorts);
        string ok = ObjText(objOut, "ok", "0");
        if (ok != "1")
        {
            return "ok=0\nerror_code=" + SafeLine(ObjText(objOut, "error_code", "recon_failed")) +
                "\nerror_message=" + SafeLine(ObjText(objOut, "error_message", "enhancement failed"));
        }
        byte[] respondedUdp = new byte[0];
        binOut.TryGetValue("u", out respondedUdp);
        if (respondedUdp == null) respondedUdp = new byte[0];
        StringBuilder outSb = new StringBuilder();
        outSb.Append("ok=1\n");
        outSb.Append("bn=").Append(ObjText(objOut, "bn", "[]")).Append('\n');
        outSb.Append("fp=").Append(ObjText(objOut, "fp", "[]")).Append('\n');
        outSb.Append("ur=").Append(ObjText(objOut, "ur", "[]")).Append('\n');
        outSb.Append("u=").Append(HexEncode(respondedUdp)).Append('\n');
        return outSb.ToString();
    }

    private static void PutMapArg(Dictionary<string, byte[]> args, Dictionary<string, string> map, string key, string def)
    {
        args[key] = Encoding.UTF8.GetBytes(MapValue(map, key, def));
    }

    private static List<int> ParseCsvPorts(string raw)
    {
        List<int> list = new List<int>();
        if (raw == null) return list;
        string[] parts = raw.Split(new char[] { ',', ';', ' ', '\t', '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < parts.Length; i++)
        {
            int p;
            if (int.TryParse(parts[i], NumberStyles.Integer, CultureInfo.InvariantCulture, out p) && p >= 1 && p <= 65535 && !list.Contains(p))
            {
                list.Add(p);
            }
        }
        list.Sort();
        return list;
    }

    private static byte[] PackCsvPorts(string raw)
    {
        List<int> ports = ParseCsvPorts(raw);
        byte[] packed = new byte[ports.Count * 2];
        for (int i = 0; i < ports.Count; i++)
        {
            packed[i * 2] = (byte)((ports[i] >> 8) & 0xff);
            packed[i * 2 + 1] = (byte)(ports[i] & 0xff);
        }
        return packed;
    }

    private static string MapValue(Dictionary<string, string> map, string key, string def)
    {
        string v;
        if (!map.TryGetValue(key, out v) || v == null) return def;
        return v;
    }

    private static string ObjText(Dictionary<string, object> obj, string key, string def)
    {
        object v;
        if (!obj.TryGetValue(key, out v) || v == null) return def;
        if (v is string) return (string)v;
        return Convert.ToString(v, CultureInfo.InvariantCulture);
    }

    private static string SafeLine(string s)
    {
        if (s == null) return "";
        return s.Replace("\r", " ").Replace("\n", " ");
    }

    private static Dictionary<string, string> ParseFlatJsonObject(string raw)
    {
        if (raw == null) return null;
        int i = 0; int n = raw.Length;
        while (i < n && char.IsWhiteSpace(raw[i])) i++;
        if (i >= n || raw[i] != '{') return null;
        i++;
        Dictionary<string, string> map = new Dictionary<string, string>();
        while (i < n)
        {
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i < n && raw[i] == '}') return map;
            string key = ReadJsonString(raw, ref i);
            if (key == null) return null;
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i >= n || raw[i] != ':') return null;
            i++;
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i >= n) return null;
            string val = null;
            if (raw[i] == '"') val = ReadJsonString(raw, ref i);
            else if (raw[i] == '{' || raw[i] == '[') return null;
            else
            {
                int start = i;
                while (i < n && raw[i] != ',' && raw[i] != '}' && !char.IsWhiteSpace(raw[i])) i++;
                string token = raw.Substring(start, i - start);
                val = token == "null" ? "" : token;
            }
            if (val == null) return null;
            map[key] = val;
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i < n && raw[i] == ',') { i++; continue; }
            if (i < n && raw[i] == '}') return map;
            return null;
        }
        return map;
    }

    private static string ReadJsonString(string raw, ref int i)
    {
        int n = raw.Length;
        if (i >= n || raw[i] != '"') return null;
        i++;
        StringBuilder sb = new StringBuilder();
        while (i < n)
        {
            char c = raw[i++];
            if (c == '"') return sb.ToString();
            if (c == '\\')
            {
                if (i >= n) return null;
                char e = raw[i++];
                if (e == '"' || e == '\\' || e == '/') sb.Append(e);
                else if (e == 'b') sb.Append('\b');
                else if (e == 'f') sb.Append('\f');
                else if (e == 'n') sb.Append('\n');
                else if (e == 'r') sb.Append('\r');
                else if (e == 't') sb.Append('\t');
                else if (e == 'u' && i + 4 <= n)
                {
                    int val;
                    if (int.TryParse(raw.Substring(i, 4), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out val)) sb.Append((char)val);
                    i += 4;
                }
                else sb.Append(e);
            }
            else sb.Append(c);
        }
        return null;
    }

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

public static class ReconBridge
{
    public static string Run(string action, string argsJson)
    {
        return NoOnePlugin.BridgeRun(action, argsJson);
    }
}
