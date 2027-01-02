using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;

public sealed class NoOnePlugin
{
    private const int QtypeA = 1;
    private static readonly Random Rnd = new Random();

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
            Run(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            Run(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x5245434F; }

    private static Dictionary<string, byte[]> ToBytesMap(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> res = new Dictionary<string, byte[]>();
        foreach (KeyValuePair<string, object> kv in input)
        {
            if (kv.Value == null) continue;
            if (kv.Value is byte[]) { res[kv.Key] = (byte[])kv.Value; continue; }
            if (kv.Value is string) { res[kv.Key] = Encoding.UTF8.GetBytes((string)kv.Value); continue; }
            res[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture));
        }
        return res;
    }

    private static void Run(Dictionary<string, byte[]> args, Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string action = ArgStr(args, "a", "").Trim();
        try
        {
            if (action == "dns_query") { WriteOk(objOut, binOut, action, HandleDnsQuery(args)); return; }
            if (action == "dns_bulk") { WriteOk(objOut, binOut, action, HandleDnsBulk(args)); return; }
            if (action == "udp_probe") { WriteOk(objOut, binOut, action, HandleUdpProbe(args)); return; }
            if (action == "tcp_probe") { WriteOk(objOut, binOut, action, HandleTcpProbe(args)); return; }
            if (action == "icmp_probe") { WriteOk(objOut, binOut, action, HandleIcmpProbe(args)); return; }
            if (action == "smb_probe") { WriteOk(objOut, binOut, action, HandleSmbProbe(args)); return; }
            if (action == "netbios_probe") { WriteOk(objOut, binOut, action, HandleNetbiosProbe(args)); return; }
            if (action == "oxid_probe") { WriteOk(objOut, binOut, action, HandleOxidProbe(args)); return; }
            if (action == "ms17_probe") { WriteOk(objOut, binOut, action, HandleMs17Probe(args)); return; }
            WriteErr(objOut, binOut, "invalid_action", "unsupported action " + action);
        }
        catch (ReconErr err)
        {
            WriteErr(objOut, binOut, err.Code, err.Message);
        }
        catch (Exception ex)
        {
            WriteErr(objOut, binOut, "recon_failed", ex.GetType().Name + ": " + ex.Message);
        }
    }

    private static void WriteOk(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string action, string resultJson)
    {
        PutStr(objOut, binOut, "ok", "1");
        PutStr(objOut, binOut, "action", action);
        PutStr(objOut, binOut, "result", resultJson);
        PutStr(objOut, binOut, "ms", "0");
        PutStr(objOut, binOut, "b", "dotnet");
    }

    private static void WriteErr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string code, string msg)
    {
        PutStr(objOut, binOut, "ok", "0");
        PutStr(objOut, binOut, "error_code", code);
        PutStr(objOut, binOut, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
    }

    private class ReconErr : Exception
    {
        public readonly string Code;
        public ReconErr(string code, string msg) : base(msg) { Code = code; }
    }

    private class TimeoutErr : Exception
    {
        public TimeoutErr(string msg) : base(msg) { }
    }

    private class ClosedErr : Exception
    {
        public ClosedErr(string msg) : base(msg) { }
    }

    private class PingCapture
    {
        private readonly object sync = new object();
        private readonly StringBuilder text = new StringBuilder();
        private readonly int maxChars;
        public PingCapture(int maxChars) { this.maxChars = maxChars; }
        public void Append(char[] buf, int count)
        {
            lock (sync)
            {
                if (text.Length >= maxChars) return;
                int room = maxChars - text.Length;
                if (count > room) count = room;
                if (count > 0) text.Append(buf, 0, count);
            }
        }
        public string GetText()
        {
            lock (sync) { return text.ToString(); }
        }
    }

    private class PingPipeReader
    {
        private readonly StreamReader reader;
        private readonly PingCapture capture;
        public PingPipeReader(StreamReader reader, PingCapture capture)
        {
            this.reader = reader;
            this.capture = capture;
        }
        public void Pump()
        {
            try
            {
                char[] buf = new char[1024];
                while (true)
                {
                    int n = reader.Read(buf, 0, buf.Length);
                    if (n <= 0) break;
                    capture.Append(buf, n);
                }
            }
            catch (Exception) { }
        }
    }

    private class UdpOutcome
    {
        public string Status = "error";
        public byte[] Data = new byte[0];
        public string Source = "";
        public string ErrorCode = "";
        public string ErrorMessage = "";
    }

    private class DnsOutcome
    {
        public string Query = "";
        public string RecordType = "A";
        public string ResolverMode = "dns";
        public string Method = "dns_udp";
        public string Server = "";
        public int ServerPort = 53;
        public string Status = "error";
        public int Rcode = 0;
        public string RcodeName = "";
        public bool Truncated = false;
        public string RawHex = "";
        public string ErrorCode = "";
        public string ErrorMessage = "";
        public List<string[]> Answers = new List<string[]>();
        public List<string> Addresses = new List<string>();
        public int AddressCount = 0;
        public List<string[]> Authorities = new List<string[]>();
        public List<string[]> Additionals = new List<string[]>();

        public string ToJson(long elapsedMs)
        {
            StringBuilder sb = new StringBuilder();
            sb.Append("{\"action\":\"dns_query\",\"query\":"); Json.Str(sb, Query);
            sb.Append(",\"record_type\":"); Json.Str(sb, RecordType);
            sb.Append(",\"resolver_mode\":"); Json.Str(sb, ResolverMode);
            sb.Append(",\"method\":"); Json.Str(sb, Method);
            sb.Append(",\"server\":"); Json.Str(sb, Server);
            sb.Append(",\"server_port\":").Append(ServerPort);
            sb.Append(",\"status\":"); Json.Str(sb, Status);
            sb.Append(",\"rcode\":").Append(Rcode);
            sb.Append(",\"rcode_name\":"); Json.Str(sb, RcodeName);
            sb.Append(",\"answers\":"); WriteRecords(sb, Answers);
            if (ResolverMode == "system")
            {
                sb.Append(",\"addresses\":[");
                for (int i = 0; i < Addresses.Count; i++)
                {
                    if (i > 0) sb.Append(',');
                    Json.Str(sb, Addresses[i]);
                }
                sb.Append("],\"address_count\":").Append(AddressCount);
            }
            sb.Append(",\"authorities\":"); WriteRecords(sb, Authorities);
            sb.Append(",\"additionals\":"); WriteRecords(sb, Additionals);
            sb.Append(",\"truncated\":").Append(Truncated ? "true" : "false");
            if (RawHex.Length > 0) { sb.Append(",\"raw_response_hex\":"); Json.Str(sb, RawHex); }
            if (ErrorCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, ErrorCode); }
            if (ErrorMessage.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, ErrorMessage); }
            sb.Append(",\"duration_ms\":").Append(elapsedMs).Append("}");
            return sb.ToString();
        }
    }

    private static void WriteRecords(StringBuilder sb, List<string[]> recs)
    {
        sb.Append("[");
        for (int i = 0; i < recs.Count; i++)
        {
            if (i > 0) sb.Append(',');
            string[] r = recs[i];
            sb.Append("{\"name\":"); Json.Str(sb, r[0]);
            sb.Append(",\"type\":"); Json.Str(sb, r[1]);
            sb.Append(",\"class\":"); Json.Str(sb, r[2]);
            sb.Append(",\"ttl\":").Append(r[3]);
            sb.Append(",\"data\":"); Json.Str(sb, r[4]);
            if (r.Length > 5 && r[5].Length > 0) { sb.Append(",\"raw_hex\":"); Json.Str(sb, r[5]); }
            sb.Append("}");
        }
        sb.Append("]");
    }

    private static int QtypeId(string rt)
    {
        if (rt == "NS") return 2;
        if (rt == "CNAME") return 5;
        if (rt == "SOA") return 6;
        if (rt == "PTR") return 12;
        if (rt == "MX") return 15;
        if (rt == "TXT") return 16;
        if (rt == "AAAA") return 28;
        if (rt == "SRV") return 33;
        if (rt == "ANY") return 255;
        if (rt == "CAA") return 257;
        return 1;
    }

    private static string QtypeName(int t)
    {
        if (t == 1) return "A";
        if (t == 2) return "NS";
        if (t == 5) return "CNAME";
        if (t == 6) return "SOA";
        if (t == 12) return "PTR";
        if (t == 15) return "MX";
        if (t == 16) return "TXT";
        if (t == 28) return "AAAA";
        if (t == 33) return "SRV";
        if (t == 255) return "ANY";
        if (t == 257) return "CAA";
        return "TYPE" + t.ToString(CultureInfo.InvariantCulture);
    }

    private static string RcodeName(int r)
    {
        if (r == 0) return "NOERROR";
        if (r == 1) return "FORMERR";
        if (r == 2) return "SERVFAIL";
        if (r == 3) return "NXDOMAIN";
        if (r == 4) return "NOTIMP";
        if (r == 5) return "REFUSED";
        return "RCODE" + r.ToString(CultureInfo.InvariantCulture);
    }

    private static string ServerDefault()
    {
        string[] paths = new string[] { "/etc/resolv.conf", "/etc/resolver/resolv.conf" };
        foreach (string path in paths)
        {
            try
            {
                if (!File.Exists(path)) continue;
                string[] lines = File.ReadAllLines(path);
                foreach (string line in lines)
                {
                    string t = line.Trim();
                    if (t.StartsWith("nameserver"))
                    {
                        string[] parts = t.Split(new char[] { ' ', '\t' }, StringSplitOptions.RemoveEmptyEntries);
                        if (parts.Length >= 2 && parts[1].Length > 0)
                        {
                            string s = parts[1];
                            int pct = s.IndexOf('%');
                            if (pct > 0) s = s.Substring(0, pct);
                            return s;
                        }
                    }
                }
            }
            catch (Exception) { }
        }
        return "8.8.8.8";
    }

    private static byte[] DnsEncodeName(string name)
    {
        string n = name;
        while (n.EndsWith(".")) n = n.Substring(0, n.Length - 1);
        MemoryStream ms = new MemoryStream();
        if (n.Length > 0)
        {
            string[] parts = n.Split('.');
            foreach (string part in parts)
            {
                byte[] lb = Encoding.UTF8.GetBytes(part);
                if (lb.Length == 0) continue;
                ms.WriteByte((byte)lb.Length);
                ms.Write(lb, 0, lb.Length);
            }
        }
        ms.WriteByte(0);
        return ms.ToArray();
    }

    private static byte[] BuildDnsQuery(int id, string name, int qtype)
    {
        byte[] qn = DnsEncodeName(name);
        MemoryStream ms = new MemoryStream();
        ms.WriteByte((byte)((id >> 8) & 0xff)); ms.WriteByte((byte)(id & 0xff));
        ms.WriteByte(1); ms.WriteByte(0);
        ms.WriteByte(0); ms.WriteByte(1);
        ms.Write(new byte[6], 0, 6);
        ms.Write(qn, 0, qn.Length);
        ms.WriteByte((byte)((qtype >> 8) & 0xff)); ms.WriteByte((byte)(qtype & 0xff));
        ms.WriteByte(0); ms.WriteByte(1);
        return ms.ToArray();
    }

    private static string ReadDnsName(byte[] buf, int offset, out int next)
    {
        StringBuilder sb = new StringBuilder();
        int pos = offset;
        int nextPos = -1;
        int jumps = 0;
        bool first = true;
        while (pos < buf.Length)
        {
            int len = buf[pos];
            if (len == 0) { pos++; if (nextPos < 0) nextPos = pos; break; }
            if ((len & 0xc0) == 0xc0)
            {
                if (pos + 1 >= buf.Length) throw new Exception("truncated DNS compression pointer");
                if (nextPos < 0) nextPos = pos + 2;
                pos = ((len & 0x3f) << 8) | buf[pos + 1];
                jumps++;
                if (jumps > 128) throw new Exception("DNS compression pointer loop");
                continue;
            }
            if (len > 63 || pos + 1 + len > buf.Length) throw new Exception("invalid DNS label");
            if (!first) sb.Append('.');
            first = false;
            sb.Append(Latin1String(buf, pos + 1, len));
            pos += 1 + len;
        }
        if (nextPos < 0) nextPos = pos;
        next = nextPos;
        return sb.Length == 0 ? "." : sb.ToString();
    }

    private static string Ipv6String(byte[] b)
    {
        int[] g = new int[8];
        for (int i = 0; i < 8; i++) g[i] = (b[i * 2] << 8) | b[i * 2 + 1];
        int bestStart = -1; int bestLen = 0;
        for (int i = 0; i < 8; )
        {
            if (g[i] != 0) { i++; continue; }
            int j = i;
            while (j < 8 && g[j] == 0) j++;
            if (j - i > bestLen && j - i >= 2) { bestStart = i; bestLen = j - i; }
            i = j;
        }
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < 8; )
        {
            if (i == bestStart)
            {
                sb.Append("::");
                i += bestLen;
                continue;
            }
            if (sb.Length > 0 && sb[sb.Length - 1] != ':') sb.Append(':');
            sb.Append(g[i].ToString("x", CultureInfo.InvariantCulture));
            i++;
        }
        if (sb.Length == 0) return "::";
        return sb.ToString();
    }

    private static ushort U16Be(byte[] b, int off) { return (ushort)((b[off] << 8) | b[off + 1]); }
    private static uint U32Be(byte[] b, int off) { return ((uint)b[off] << 24) | ((uint)b[off + 1] << 16) | ((uint)b[off + 2] << 8) | b[off + 3]; }
    private static ushort U16Le(byte[] b, int off) { return (ushort)(b[off] | (b[off + 1] << 8)); }
    private static uint U32Le(byte[] b, int off) { return (uint)b[off] | ((uint)b[off + 1] << 8) | ((uint)b[off + 2] << 16) | ((uint)b[off + 3] << 24); }
    private static void W16Le(byte[] b, int off, int v) { b[off] = (byte)(v & 0xff); b[off + 1] = (byte)((v >> 8) & 0xff); }
    private static void W32Le(byte[] b, int off, uint v) { b[off] = (byte)(v & 0xff); b[off + 1] = (byte)((v >> 8) & 0xff); b[off + 2] = (byte)((v >> 16) & 0xff); b[off + 3] = (byte)((v >> 24) & 0xff); }
    private static byte[] Le16Bytes(int v) { return new byte[] { (byte)(v & 0xff), (byte)((v >> 8) & 0xff) }; }

    private static string Latin1String(byte[] b, int off, int len)
    {
        char[] chars = new char[len];
        for (int i = 0; i < len; i++) chars[i] = (char)b[off + i];
        return new string(chars);
    }

    private static byte[] Latin1Bytes(string s)
    {
        byte[] b = new byte[s.Length];
        for (int i = 0; i < s.Length; i++) b[i] = (byte)(s[i] & 0xff);
        return b;
    }

    private static string Hex(byte[] b)
    {
        if (b == null) return "";
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static string Hex(byte[] b, int off, int len)
    {
        StringBuilder sb = new StringBuilder(len * 2);
        for (int i = 0; i < len; i++) sb.Append(b[off + i].ToString("x2", CultureInfo.InvariantCulture));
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
            int hi = HexVal(t[i * 2]);
            int lo = HexVal(t[i * 2 + 1]);
            if (hi < 0 || lo < 0) throw new ArgumentException("invalid hex character");
            outBytes[i] = (byte)((hi << 4) | lo);
        }
        return outBytes;
    }

    private static int HexVal(char c)
    {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static byte[] Slice(byte[] b, int off, int len)
    {
        if (off < 0) off = 0;
        if (len < 0) len = 0;
        if (off > b.Length) off = b.Length;
        if (off + len > b.Length) len = b.Length - off;
        byte[] o = new byte[len];
        Buffer.BlockCopy(b, off, o, 0, len);
        return o;
    }

    private static byte[] Cat(params byte[][] arrays)
    {
        int total = 0;
        foreach (byte[] a in arrays) if (a != null) total += a.Length;
        byte[] o = new byte[total];
        int off = 0;
        foreach (byte[] a in arrays)
        {
            if (a == null) continue;
            Buffer.BlockCopy(a, 0, o, off, a.Length);
            off += a.Length;
        }
        return o;
    }

    private static byte[] ReadExact(Socket sock, int n, long deadlineMs)
    {
        byte[] outBytes = new byte[n];
        int off = 0;
        while (off < n)
        {
            int rem = (int)(deadlineMs - NowMs());
            if (rem <= 0) throw new TimeoutErr("read timeout");
            sock.ReceiveTimeout = Math.Min(rem, 60000);
            int r;
            try { r = sock.Receive(outBytes, off, n - off, SocketFlags.None); }
            catch (SocketException se) { throw MapSocketReadException(se); }
            if (r <= 0) throw new ClosedErr("connection closed");
            off += r;
        }
        return outBytes;
    }

    private static Exception MapSocketReadException(SocketException se)
    {
        if (se.SocketErrorCode == SocketError.TimedOut) return new TimeoutErr("read timeout");
        if (se.SocketErrorCode == SocketError.ConnectionReset || se.SocketErrorCode == SocketError.ConnectionAborted) return new ClosedErr("connection reset");
        if (se.SocketErrorCode == SocketError.NotConnected) return new ClosedErr("connection closed");
        return se;
    }

    private static bool IsTimeout(Exception ex)
    {
        if (ex is TimeoutErr) return true;
        SocketException se = ex as SocketException;
        if (se != null) return se.SocketErrorCode == SocketError.TimedOut;
        return ex.Message.ToLowerInvariant().IndexOf("timed out") >= 0;
    }

    private static Socket ConnectTcp(string host, int port, int timeoutMs)
    {
        IPAddress[] addrs;
        try { addrs = Dns.GetHostAddresses(host); }
        catch (Exception ex)
        {
            if (host == "127.0.0.1" || host == "::1") addrs = new IPAddress[] { IPAddress.Loopback };
            else throw new ReconErr("resolve_failed", ex.Message);
        }
        if (addrs.Length == 0) throw new ReconErr("resolve_failed", "host did not resolve");
        Exception last = null;
        foreach (IPAddress addr in addrs)
        {
            Socket sock = null;
            try
            {
                sock = new Socket(addr.AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                IAsyncResult ar = sock.BeginConnect(addr, port, null, null);
                if (!ar.AsyncWaitHandle.WaitOne(timeoutMs, false))
                {
                    try { sock.Close(); } catch (Exception) { }
                    throw new TimeoutErr("connect timed out");
                }
                sock.EndConnect(ar);
                sock.NoDelay = true;
                return sock;
            }
            catch (TimeoutErr) { throw; }
            catch (SocketException se)
            {
                try { if (sock != null) sock.Close(); } catch (Exception) { }
                last = se;
                if (se.SocketErrorCode == SocketError.ConnectionRefused) throw new ReconErr("refused", se.Message);
                if (se.SocketErrorCode == SocketError.TimedOut) throw new TimeoutErr(se.Message);
                if (se.SocketErrorCode == SocketError.AccessDenied) throw new ReconErr("net_disabled", se.Message);
            }
            catch (Exception ex)
            {
                try { if (sock != null) sock.Close(); } catch (Exception) { }
                last = ex;
                if (ex is ReconErr) throw;
            }
        }
        throw new ReconErr("error", last != null ? last.Message : "connect failed");
    }

    private static byte[] NetbiosFrame(byte[] payload)
    {
        int len = payload.Length;
        byte[] h = new byte[] { 0, (byte)((len >> 16) & 0xff), (byte)((len >> 8) & 0xff), (byte)(len & 0xff) };
        return Cat(h, payload);
    }

    private static byte[] ReadNetbiosFrame(Socket sock, long deadlineMs, out string code, out string msg)
    {
        code = ""; msg = "";
        while (true)
        {
            try
            {
                byte[] hdr = ReadExact(sock, 4, deadlineMs);
                int type = hdr[0];
                int len = (hdr[1] << 16) | (hdr[2] << 8) | hdr[3];
                if (len < 0 || len > 16777216) { code = "error"; msg = "invalid SMB frame length"; return null; }
                byte[] body = ReadExact(sock, len, deadlineMs);
                if (type == 0x85) continue;
                if (type != 0) { code = "error"; msg = "unexpected NetBIOS session type " + type.ToString(); return null; }
                return Cat(hdr, body);
            }
            catch (TimeoutErr) { code = "timeout"; msg = "read timeout"; return null; }
            catch (ClosedErr) { code = "closed"; msg = "connection closed"; return null; }
            catch (SocketException se) { code = "error"; msg = se.Message; return null; }
            catch (Exception ex) { code = "error"; msg = ex.Message; return null; }
        }
    }

    private static UdpOutcome UdpExchange(string host, int port, byte[] payload, int timeoutMs, bool expectResponse)
    {
        UdpOutcome outCome = new UdpOutcome();
        UdpClient client = null;
        try
        {
            IPAddress[] addrs;
            try { addrs = Dns.GetHostAddresses(host); }
            catch (Exception ex)
            {
                outCome.Status = "error"; outCome.ErrorCode = "resolve_failed"; outCome.ErrorMessage = ex.Message;
                return outCome;
            }
            if (addrs.Length == 0) { outCome.Status = "error"; outCome.ErrorCode = "resolve_failed"; outCome.ErrorMessage = "host did not resolve"; return outCome; }
            IPAddress addr = addrs[0];
            client = new UdpClient(addr.AddressFamily);
            client.Client.SendTimeout = timeoutMs;
            client.Client.ReceiveTimeout = timeoutMs;
            client.Connect(addr, port);
            client.Send(payload, payload.Length);
            if (!expectResponse)
            {
                outCome.Status = "sent";
                return outCome;
            }
            IPEndPoint remote = new IPEndPoint(addr.AddressFamily == AddressFamily.InterNetworkV6 ? IPAddress.IPv6Any : IPAddress.Any, 0);
            byte[] data = client.Receive(ref remote);
            outCome.Data = data;
            outCome.Source = remote.Address.ToString() + ":" + remote.Port.ToString(CultureInfo.InvariantCulture);
            outCome.Status = "responded";
        }
        catch (SocketException se)
        {
            if (se.SocketErrorCode == SocketError.ConnectionReset || se.SocketErrorCode == SocketError.ConnectionRefused)
            {
                outCome.Status = "error"; outCome.ErrorCode = "port_unreachable"; outCome.ErrorMessage = se.Message;
            }
            else if (se.SocketErrorCode == SocketError.TimedOut)
            {
                outCome.Status = "no_response"; outCome.ErrorCode = "timeout"; outCome.ErrorMessage = "no UDP response received before timeout";
            }
            else if (se.SocketErrorCode == SocketError.AccessDenied)
            {
                outCome.Status = "error"; outCome.ErrorCode = "net_disabled"; outCome.ErrorMessage = se.Message;
            }
            else
            {
                outCome.Status = "error"; outCome.ErrorCode = "udp_error"; outCome.ErrorMessage = se.Message;
            }
        }
        catch (Exception ex)
        {
            outCome.Status = "error"; outCome.ErrorCode = "udp_error"; outCome.ErrorMessage = ex.Message;
        }
        finally { if (client != null) try { client.Close(); } catch (Exception) { } }
        return outCome;
    }

    private static DnsOutcome DnsSystemCore(string name, string recordType)
    {
        DnsOutcome result = new DnsOutcome();
        string rt = (recordType == null ? "A" : recordType).ToUpperInvariant();
        string qname = name;
        while (qname.EndsWith(".")) qname = qname.Substring(0, qname.Length - 1);
        result.Query = qname;
        result.RecordType = rt;
        result.ResolverMode = "system";
        result.Method = "system_resolver";
        result.Server = "";
        result.ServerPort = 0;
        try
        {
            IPAddress[] found = Dns.GetHostAddresses(qname);
            if (found != null)
            {
                for (int i = 0; i < found.Length && result.Addresses.Count < 64; i++)
                {
                    if (found[i] == null) continue;
                    string addr = Cap(found[i].ToString(), 200);
                    if (addr.Length == 0 || result.Addresses.Contains(addr)) continue;
                    result.Addresses.Add(addr);
                }
            }
            result.AddressCount = result.Addresses.Count;
            if (result.Addresses.Count == 0)
            {
                result.ErrorCode = "resolve_failed";
                result.ErrorMessage = "resolver returned no addresses for " + Cap(qname, 200);
            }
            else
            {
                result.Status = "ok";
                result.Rcode = 0;
                result.RcodeName = "NOERROR";
                for (int i = 0; i < result.Addresses.Count; i++)
                {
                    string addr = result.Addresses[i];
                    string type = addr.IndexOf(':') >= 0 ? "AAAA" : "A";
                    result.Answers.Add(new string[] { qname, type, "IN", "0", addr });
                }
            }
        }
        catch (Exception ex)
        {
            result.Addresses.Clear();
            result.AddressCount = 0;
            result.ErrorCode = "resolve_failed";
            result.ErrorMessage = Cap(ex.Message.Length > 0 ? ex.Message : ex.GetType().Name, 500);
        }
        return result;
    }

    private static DnsOutcome DnsQueryCore(string name, string recordType, string serverRaw, int port, int timeoutMs, string resolverMode)
    {
        if (resolverMode == "system") return DnsSystemCore(name, recordType);
        Stopwatch sw = Stopwatch.StartNew();
        DnsOutcome result = new DnsOutcome();
        string server = serverRaw.Length > 0 ? serverRaw : ServerDefault();
        string rt = (recordType == null ? "A" : recordType).ToUpperInvariant();
        int qtype = QtypeId(rt);
        string qname = name;
        while (qname.EndsWith(".")) qname = qname.Substring(0, qname.Length - 1);
        result.Query = qname; result.RecordType = rt; result.Server = server; result.ServerPort = port;
        int id = Rnd.Next(0, 65536);
        byte[] query = BuildDnsQuery(id, qname, qtype);
        byte[] resp = null;
        UdpOutcome udp = UdpExchange(server, port, query, timeoutMs, true);
        if (udp.Status == "no_response")
        {
            result.Status = "timeout"; result.ErrorCode = "dns_timeout"; result.ErrorMessage = "DNS query timed out";
        }
        else if (udp.Status == "error")
        {
            result.Status = "error"; result.ErrorCode = udp.ErrorCode == "net_disabled" ? "net_disabled" : "dns_error"; result.ErrorMessage = udp.ErrorMessage;
        }
        else
        {
            resp = udp.Data;
            if (resp.Length >= 4 && (U16Be(resp, 2) & 0x0200) != 0)
            {
                int remaining = (int)Math.Max(100, timeoutMs - sw.ElapsedMilliseconds);
                try
                {
                    resp = DnsTcpQuery(server, port, query, remaining);
                }
                catch (Exception ex)
                {
                    resp = null;
                    result.Status = "error"; result.ErrorCode = "dns_error"; result.ErrorMessage = ex.Message;
                }
            }
        }
        if (resp != null)
        {
            result.RawHex = Hex(resp);
            try
            {
                ParseDns(resp, id, result);
                int flags = U16Be(resp, 2);
                int rcode = flags & 0x0f;
                result.Rcode = rcode; result.RcodeName = RcodeName(rcode); result.Truncated = (flags & 0x0200) != 0;
                if (rcode == 0) result.Status = "ok";
                else if (rcode == 3) result.Status = "nxdomain";
                else if (rcode == 2) result.Status = "servfail";
                else if (rcode == 5) result.Status = "refused";
                else result.Status = "error";
                result.ErrorCode = ""; result.ErrorMessage = "";
            }
            catch (Exception ex)
            {
                result.Status = "error"; result.ErrorCode = "dns_error"; result.ErrorMessage = ex.Message;
            }
        }
        return result;
    }

    private static byte[] DnsTcpQuery(string server, int port, byte[] query, int timeoutMs)
    {
        Socket sock = ConnectTcp(server, port, timeoutMs);
        try
        {
            byte[] frame = new byte[2 + query.Length];
            frame[0] = (byte)((query.Length >> 8) & 0xff);
            frame[1] = (byte)(query.Length & 0xff);
            Buffer.BlockCopy(query, 0, frame, 2, query.Length);
            sock.Send(frame);
            long deadline = NowMs() + timeoutMs;
            byte[] hdr = ReadExact(sock, 2, deadline);
            int len = U16Be(hdr, 0);
            return ReadExact(sock, len, deadline);
        }
        finally { try { sock.Close(); } catch (Exception) { } }
    }

    private static void ParseDns(byte[] buf, int id, DnsOutcome result)
    {
        if (buf.Length < 12) throw new Exception("DNS response shorter than 12 bytes");
        if (U16Be(buf, 0) != id) throw new Exception("DNS transaction id mismatch");
        int qd = U16Be(buf, 4); int an = U16Be(buf, 6); int ns = U16Be(buf, 8); int ar = U16Be(buf, 10);
        int off = 12;
        for (int i = 0; i < qd; i++)
        {
            int next;
            ReadDnsName(buf, off, out next);
            off = next + 4;
            if (off > buf.Length) throw new Exception("truncated DNS question");
        }
        int total = an + ns + ar;
        for (int i = 0; i < total; i++)
        {
            int next;
            string rname = ReadDnsName(buf, off, out next);
            off = next;
            if (off + 10 > buf.Length) throw new Exception("truncated DNS record header");
            int type = U16Be(buf, off);
            uint ttl = U32Be(buf, off + 4);
            int rdlen = U16Be(buf, off + 8);
            off += 10;
            if (off + rdlen > buf.Length) throw new Exception("truncated DNS rdata");
            byte[] rdata = Slice(buf, off, rdlen);
            string data = "";
            string rawHex = "";
            try
            {
                if (type == 1)
                {
                    if (rdlen == 4) data = rdata[0] + "." + rdata[1] + "." + rdata[2] + "." + rdata[3];
                    else rawHex = Hex(rdata);
                }
                else if (type == 28)
                {
                    if (rdlen == 16) data = Ipv6String(rdata); else rawHex = Hex(rdata);
                }
                else if (type == 2 || type == 5 || type == 12)
                {
                    int n2; data = ReadDnsName(buf, off, out n2);
                }
                else if (type == 15)
                {
                    if (rdlen >= 3) { int n2; data = U16Be(buf, off).ToString(CultureInfo.InvariantCulture) + " " + ReadDnsName(buf, off + 2, out n2); }
                }
                else if (type == 16)
                {
                    StringBuilder txt = new StringBuilder();
                    int p = 0;
                    while (p < rdata.Length)
                    {
                        int l = rdata[p++];
                        if (p + l > rdata.Length) break;
                        txt.Append(Encoding.UTF8.GetString(rdata, p, l));
                        p += l;
                    }
                    data = txt.ToString();
                }
                else if (type == 6)
                {
                    int n1; string mn = ReadDnsName(buf, off, out n1);
                    int n2; string rn = ReadDnsName(buf, n1, out n2);
                    if (n2 + 20 <= buf.Length)
                    {
                        data = mn + " " + rn + " " + U32Be(buf, n2).ToString(CultureInfo.InvariantCulture) + " " + U32Be(buf, n2 + 4).ToString(CultureInfo.InvariantCulture) + " " +
                            U32Be(buf, n2 + 8).ToString(CultureInfo.InvariantCulture) + " " + U32Be(buf, n2 + 12).ToString(CultureInfo.InvariantCulture) + " " + U32Be(buf, n2 + 16).ToString(CultureInfo.InvariantCulture);
                    }
                }
                else if (type == 33)
                {
                    if (rdlen >= 7)
                    {
                        int n2; string target = ReadDnsName(buf, off + 6, out n2);
                        data = U16Be(rdata, 0).ToString(CultureInfo.InvariantCulture) + " " + U16Be(rdata, 2).ToString(CultureInfo.InvariantCulture) + " " + U16Be(rdata, 4).ToString(CultureInfo.InvariantCulture) + " " + target;
                    }
                }
                else if (type == 257)
                {
                    if (rdlen >= 2)
                    {
                        int flagsByte = rdata[0]; int tagLen = rdata[1];
                        if (2 + tagLen <= rdlen)
                        {
                            string tag = Latin1String(rdata, 2, tagLen);
                            string val = Encoding.UTF8.GetString(rdata, 2 + tagLen, rdlen - 2 - tagLen);
                            data = flagsByte.ToString(CultureInfo.InvariantCulture) + " " + tag + " \"" + val + "\"";
                        }
                    }
                }
            }
            catch (Exception) { data = ""; }
            if (data.Length == 0 && rawHex.Length == 0) rawHex = Hex(rdata);
            string[] rec = new string[] { rname, QtypeName(type), "IN", ttl.ToString(CultureInfo.InvariantCulture), data, rawHex };
            if (i < an) result.Answers.Add(rec);
            else if (i < an + ns) result.Authorities.Add(rec);
            else result.Additionals.Add(rec);
            off += rdlen;
        }
    }

    private static string HandleDnsQuery(Dictionary<string, byte[]> args)
    {
        string name = ArgStr(args, "n", "").Trim();
        string rt = ArgStr(args, "rt", "A").Trim().ToUpperInvariant();
        string mode = ArgStr(args, "rm", "dns").Trim().ToLowerInvariant();
        string server = ArgStr(args, "s", "").Trim();
        string spRaw = ArgStr(args, "sp", "").Trim();
        int timeout = Math.Max(100, ArgInt(args, "t", 3000));
        if (name.Length == 0) throw new ReconErr("invalid_name", "DNS name is required");
        if (mode != "dns" && mode != "system") throw new ReconErr("invalid_resolver_mode", "resolver_mode must be dns or system");
        int port;
        if (mode == "system")
        {
            port = spRaw.Length == 0 ? 0 : ArgInt(args, "sp", -1);
            if (server.Length > 0 || port != 0) throw new ReconErr("invalid_resolver_mode", "server and server_port cannot be set when resolver_mode is system");
        }
        else
        {
            port = spRaw.Length == 0 ? 53 : ArgInt(args, "sp", 53);
        }
        Stopwatch sw = Stopwatch.StartNew();
        DnsOutcome r = DnsQueryCore(name, rt, server, port, timeout, mode);
        if (r.ErrorCode == "net_disabled") throw new ReconErr("net_disabled", r.ErrorMessage);
        return r.ToJson(sw.ElapsedMilliseconds);
    }

    private static List<string> ParseJsonStringArray(string raw)
    {
        List<string> list = null;
        int i = 0; int n = raw.Length;
        while (i < n && char.IsWhiteSpace(raw[i])) i++;
        if (i >= n || raw[i] != '[') return null;
        list = new List<string>();
        i++;
        while (i < n)
        {
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i < n && raw[i] == ']') return list;
            if (i >= n || raw[i] != '"') return null;
            i++;
            StringBuilder sb = new StringBuilder();
            bool closed = false;
            while (i < n)
            {
                char c = raw[i++];
                if (c == '"') { closed = true; break; }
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
            if (!closed) return null;
            list.Add(sb.ToString());
            while (i < n && char.IsWhiteSpace(raw[i])) i++;
            if (i < n && raw[i] == ',') { i++; continue; }
            if (i < n && raw[i] == ']') return list;
            return null;
        }
        return null;
    }

    private static string HandleDnsBulk(Dictionary<string, byte[]> args)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string raw = ArgStr(args, "ns", "[]");
        List<string> names = ParseJsonStringArray(raw);
        if (names == null) throw new ReconErr("invalid_names", "names must be a JSON array");
        string rt = ArgStr(args, "rt", "A").Trim().ToUpperInvariant();
        string mode = ArgStr(args, "rm", "dns").Trim().ToLowerInvariant();
        if (mode != "dns" && mode != "system") throw new ReconErr("invalid_resolver_mode", "resolver_mode must be dns or system");
        string serverRaw = ArgStr(args, "s", "").Trim();
        string spRaw = ArgStr(args, "sp", "").Trim();
        string server;
        int port;
        if (mode == "system")
        {
            port = spRaw.Length == 0 ? 0 : ArgInt(args, "sp", -1);
            if (serverRaw.Length > 0 || port != 0) throw new ReconErr("invalid_resolver_mode", "server and server_port cannot be set when resolver_mode is system");
            server = "";
            port = 0;
        }
        else
        {
            server = serverRaw.Length == 0 ? ServerDefault() : serverRaw;
            port = spRaw.Length == 0 ? 53 : ArgInt(args, "sp", 53);
        }
        int timeout = Math.Max(100, ArgInt(args, "t", 3000));
        StringBuilder items = new StringBuilder();
        int resolved = 0;
        for (int i = 0; i < names.Count; i++)
        {
            string name = names[i];
            Stopwatch itemSw = Stopwatch.StartNew();
            DnsOutcome q = DnsQueryCore(name, rt, server, port, timeout, mode);
            if (q.ErrorCode == "net_disabled") throw new ReconErr("net_disabled", q.ErrorMessage);
            if (q.Status == "ok") resolved++;
            if (i > 0) items.Append(',');
            items.Append("{\"name\":"); Json.Str(items, name);
            items.Append(",\"status\":"); Json.Str(items, q.Status);
            items.Append(",\"rcode\":").Append(q.Rcode);
            items.Append(",\"rcode_name\":"); Json.Str(items, q.RcodeName);
            items.Append(",\"answers\":"); WriteRecords(items, q.Answers);
            if (mode == "system")
            {
                items.Append(",\"addresses\":[");
                for (int ai = 0; ai < q.Addresses.Count; ai++)
                {
                    if (ai > 0) items.Append(',');
                    Json.Str(items, q.Addresses[ai]);
                }
                items.Append("],\"address_count\":").Append(q.AddressCount);
            }
            items.Append(",\"duration_ms\":").Append(itemSw.ElapsedMilliseconds);
            if (q.ErrorCode.Length > 0) { items.Append(",\"error_code\":"); Json.Str(items, q.ErrorCode); }
            if (q.ErrorMessage.Length > 0) { items.Append(",\"error_message\":"); Json.Str(items, q.ErrorMessage); }
            items.Append("}");
        }
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"dns_bulk\",\"record_type\":"); Json.Str(sb, rt);
        sb.Append(",\"resolver_mode\":"); Json.Str(sb, mode);
        sb.Append(",\"method\":"); Json.Str(sb, mode == "system" ? "system_resolver" : "dns_udp");
        sb.Append(",\"server\":"); Json.Str(sb, server);
        sb.Append(",\"server_port\":").Append(port);
        sb.Append(",\"total\":").Append(names.Count);
        sb.Append(",\"resolved\":").Append(resolved);
        sb.Append(",\"failed\":").Append(names.Count - resolved);
        sb.Append(",\"duration_ms\":").Append(sw.ElapsedMilliseconds);
        sb.Append(",\"results\":[").Append(items.ToString()).Append("]}");
        return sb.ToString();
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

    private static string HandleUdpProbe(Dictionary<string, byte[]> args)
    {
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 0);
        string ph = ArgStr(args, "ph", "").Trim();
        bool expectResponse = ArgBool(args, "er", true);
        int timeout = Math.Max(50, ArgInt(args, "t", 1500));
        int maxBytes = Math.Max(64, Math.Min(65536, ArgInt(args, "m", 4096)));
        if (host.Length == 0) throw new ReconErr("invalid_host", "host is required");
        if (port < 1 || port > 65535) throw new ReconErr("invalid_port", "port is required");
        byte[] payload;
        try { payload = ph.Length == 0 ? new byte[0] : HexDecode(ph); }
        catch (Exception) { throw new ReconErr("invalid_payload", "payload hex is invalid"); }
        Stopwatch sw = Stopwatch.StartNew();
        UdpOutcome u = UdpExchange(host, port, payload, timeout, expectResponse);
        if (u.Status == "error" && u.ErrorCode == "net_disabled") throw new ReconErr("net_disabled", u.ErrorMessage);
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"udp_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, u.Status);
        sb.Append(",\"expect_response\":").Append(expectResponse ? "true" : "false");
        sb.Append(",\"response_received\":").Append(u.Status == "responded" ? "true" : "false");
        sb.Append(",\"sent_hex\":"); Json.Str(sb, Hex(payload));
        sb.Append(",\"sent_bytes\":").Append(payload.Length);
        if (u.Status == "responded")
        {
            byte[] data = Slice(u.Data, 0, Math.Min(maxBytes, u.Data.Length));
            sb.Append(",\"response_hex\":"); Json.Str(sb, Hex(data));
            sb.Append(",\"response_base64\":"); Json.Str(sb, Convert.ToBase64String(data));
            sb.Append(",\"response_text\":"); Json.Str(sb, Encoding.UTF8.GetString(data));
            sb.Append(",\"response_bytes\":").Append(data.Length);
            if (u.Source.Length > 0) { sb.Append(",\"source\":"); Json.Str(sb, u.Source); }
        }
        else if (u.Status == "sent")
        {
            sb.Append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0");
        }
        else if (u.Status == "no_response")
        {
            sb.Append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0,\"error_code\":\"timeout\",\"error_message\":"); Json.Str(sb, u.ErrorMessage);
        }
        else
        {
            sb.Append(",\"response_hex\":\"\",\"response_base64\":\"\",\"response_text\":\"\",\"response_bytes\":0,\"error_code\":"); Json.Str(sb, u.ErrorCode);
            sb.Append(",\"error_message\":"); Json.Str(sb, u.ErrorMessage);
        }
        sb.Append(",\"service\":"); Json.Str(sb, UdpService(port));
        sb.Append(",\"duration_ms\":").Append(sw.ElapsedMilliseconds).Append("}");
        return sb.ToString();
    }


    private static Socket ConnectTcpProbe(string host, int port, int timeoutMs, out string kind, out string message)
    {
        kind = "connect_failed";
        message = "";
        IPAddress[] addrs;
        try { addrs = Dns.GetHostAddresses(host); }
        catch (Exception ex)
        {
            kind = "resolve_failed";
            message = ex.Message;
            return null;
        }
        if (addrs == null || addrs.Length == 0)
        {
            kind = "resolve_failed";
            message = "host did not resolve";
            return null;
        }
        long deadline = NowMs() + timeoutMs;
        for (int i = 0; i < addrs.Length; i++)
        {
            IPAddress addr = addrs[i];
            if (addr == null) continue;
            int rem = (int)(deadline - NowMs());
            if (rem <= 0)
            {
                kind = "timeout";
                message = "connect timed out";
                return null;
            }
            Socket sock = null;
            try
            {
                sock = new Socket(addr.AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                IAsyncResult ar = sock.BeginConnect(addr, port, null, null);
                if (!ar.AsyncWaitHandle.WaitOne(rem, false))
                {
                    try { sock.Close(); } catch (Exception) { }
                    kind = "timeout";
                    message = "connect timed out";
                    return null;
                }
                sock.EndConnect(ar);
                sock.NoDelay = true;
                return sock;
            }
            catch (SocketException se)
            {
                try { if (sock != null) sock.Close(); } catch (Exception) { }
                message = se.Message;
                if (se.SocketErrorCode == SocketError.ConnectionRefused) { kind = "refused"; }
                else if (se.SocketErrorCode == SocketError.TimedOut) { kind = "timeout"; }
                else if (se.SocketErrorCode == SocketError.AccessDenied) { kind = "permission_denied"; }
                else if (se.SocketErrorCode == SocketError.NetworkUnreachable
                    || se.SocketErrorCode == SocketError.HostUnreachable
                    || se.SocketErrorCode == SocketError.HostDown
                    || se.SocketErrorCode == SocketError.NetworkDown) { kind = "no_route"; }
                else { kind = "connect_failed"; }
            }
            catch (System.Security.SecurityException ex)
            {
                try { if (sock != null) sock.Close(); } catch (Exception) { }
                kind = "permission_denied";
                message = ex.Message;
            }
            catch (Exception ex)
            {
                try { if (sock != null) sock.Close(); } catch (Exception) { }
                kind = "connect_failed";
                message = ex.Message;
            }
        }
        return null;
    }

    private static byte[] ReadTcpResponse(Socket sock, int maxBytes, long deadlineMs, int timeoutMs,
                                          out bool truncated, out string errCode, out string errMsg)
    {
        truncated = false;
        errCode = "";
        errMsg = "";
        MemoryStream collected = new MemoryStream();
        try
        {
            byte[] buf = new byte[Math.Min(4096, maxBytes)];
            while (collected.Length < maxBytes)
            {
                int rem = (int)(deadlineMs - NowMs());
                if (rem <= 0)
                {
                    if (collected.Length == 0)
                    {
                        errCode = "read_timeout";
                        errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                    }
                    break;
                }
                sock.ReceiveTimeout = Math.Max(1, Math.Min(rem, 60000));
                int want = (int)Math.Min(buf.Length, maxBytes - (int)collected.Length);
                int r;
                try { r = sock.Receive(buf, 0, want, SocketFlags.None); }
                catch (SocketException se)
                {
                    if (se.SocketErrorCode == SocketError.TimedOut)
                    {
                        if (collected.Length == 0)
                        {
                            errCode = "read_timeout";
                            errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                        }
                    }
                    else
                    {
                        errCode = "read_failed";
                        errMsg = Cap(se.Message, 500);
                    }
                    break;
                }
                if (r <= 0) break;
                collected.Write(buf, 0, r);
                if (collected.Length >= maxBytes)
                {
                    truncated = true;
                    break;
                }
            }
        }
        catch (Exception ex)
        {
            errCode = "read_failed";
            errMsg = Cap(ex.Message, 500);
        }
        return collected.ToArray();
    }

    private static string HandleTcpProbe(Dictionary<string, byte[]> args)
    {
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 0);
        string ph = ArgStr(args, "ph", "");
        bool readResponse = ArgBool(args, "rr", true);
        int timeoutMs = Math.Max(100, Math.Min(15000, ArgInt(args, "t", 3000)));
        int maxBytes = Math.Max(64, Math.Min(65536, ArgInt(args, "m", 8192)));
        if (host.Length == 0) throw new ReconErr("invalid_host", "host is required");
        if (port < 1 || port > 65535) throw new ReconErr("invalid_port", "port is required");
        byte[] payload;
        try { payload = ph.Length == 0 ? new byte[0] : HexDecode(ph); }
        catch (Exception) { throw new ReconErr("invalid_payload", "payload hex is invalid"); }
        if (payload.Length > 1048576) throw new ReconErr("invalid_payload", "payload exceeds maximum (1048576 bytes)");
        Stopwatch sw = Stopwatch.StartNew();
        long deadline = NowMs() + timeoutMs;
        string status = "error";
        bool reachable = false;
        bool connected = false;
        long latencyMs = 0;
        string localAddress = "";
        string errCode = "";
        string errMsg = "";
        byte[] response = new byte[0];
        bool responseTruncated = false;
        Socket sock = null;
        try
        {
            string kind;
            string message;
            sock = ConnectTcpProbe(host, port, timeoutMs, out kind, out message);
            if (sock == null)
            {
                if (kind == "refused") status = "refused";
                else if (kind == "timeout") status = "timeout";
                else if (kind == "resolve_failed") status = "resolve_failed";
                else status = "error";
                errCode = kind == "refused" ? "connection_refused" : kind;
                errMsg = Cap(message, 500);
                latencyMs = sw.ElapsedMilliseconds;
            }
            else
            {
                connected = true;
                reachable = true;
                status = "connected";
                latencyMs = sw.ElapsedMilliseconds;
                try
                {
                    IPEndPoint localEp = sock.LocalEndPoint as IPEndPoint;
                    if (localEp != null && localEp.Port > 0)
                        localAddress = localEp.Address.ToString() + ":" + localEp.Port.ToString(CultureInfo.InvariantCulture);
                }
                catch (Exception) { }
                bool writeOk = true;
                if (payload.Length > 0)
                {
                    try
                    {
                        sock.SendTimeout = timeoutMs;
                        sock.Send(payload);
                    }
                    catch (Exception wt)
                    {
                        writeOk = false;
                        errCode = "write_failed";
                        errMsg = Cap(wt.Message, 500);
                    }
                }
                if (writeOk && readResponse)
                {
                    long remaining = deadline - NowMs();
                    if (remaining <= 0)
                    {
                        errCode = "read_timeout";
                        errMsg = "timed out waiting for response after " + timeoutMs + " ms";
                    }
                    else
                    {
                        bool truncated;
                        string rc;
                        string rm;
                        response = ReadTcpResponse(sock, maxBytes, deadline, timeoutMs, out truncated, out rc, out rm);
                        responseTruncated = truncated;
                        if (rc.Length > 0)
                        {
                            errCode = rc;
                            errMsg = rm;
                        }
                    }
                }
            }
        }
        finally
        {
            if (sock != null) try { sock.Close(); } catch (Exception) { }
        }
        long durationMs = sw.ElapsedMilliseconds;
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"tcp_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, status);
        sb.Append(",\"reachable\":").Append(reachable ? "true" : "false");
        sb.Append(",\"connected\":").Append(connected ? "true" : "false");
        sb.Append(",\"latency_ms\":").Append(latencyMs);
        sb.Append(",\"local_address\":"); Json.Str(sb, localAddress);
        sb.Append(",\"sent_hex\":"); Json.Str(sb, Hex(payload));
        sb.Append(",\"sent_bytes\":").Append(payload.Length);
        sb.Append(",\"read_response\":").Append(readResponse ? "true" : "false");
        sb.Append(",\"response_hex\":"); Json.Str(sb, Hex(response));
        sb.Append(",\"response_base64\":"); Json.Str(sb, Convert.ToBase64String(response));
        sb.Append(",\"response_text\":"); Json.Str(sb, Encoding.UTF8.GetString(response));
        sb.Append(",\"response_bytes\":").Append(response.Length);
        sb.Append(",\"response_truncated\":").Append(responseTruncated ? "true" : "false");
        sb.Append(",\"duration_ms\":").Append(durationMs);
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append("}");
        return sb.ToString();
    }

    private static bool IsDarwinPlatform()
    {
        if (Path.DirectorySeparatorChar == '\\') return false;
        string ostype = Environment.GetEnvironmentVariable("OSTYPE");
        if (!string.IsNullOrEmpty(ostype) && ostype.ToLowerInvariant().IndexOf("darwin") >= 0) return true;
        try { return File.Exists("/usr/bin/sw_vers"); } catch (Exception) { return false; }
    }

    private static string QuotePingHost(string host)
    {
        if (host.IndexOf(' ') < 0 && host.IndexOf('\t') < 0 && host.IndexOf('"') < 0) return host;
        return "\"" + host.Replace("\"", "\\\"") + "\"";
    }

    private static string HandleIcmpProbe(Dictionary<string, byte[]> args)
    {
        string host = ArgStr(args, "h", "").Trim();
        int timeoutMs = Math.Max(100, Math.Min(15000, ArgInt(args, "t", 3000)));
        if (host.Length == 0) throw new ReconErr("invalid_host", "host is required");
        long t0 = NowMs();
        bool isWindows = Path.DirectorySeparatorChar == '\\';
        int seconds = (timeoutMs + 999) / 1000;
        if (seconds < 1) seconds = 1;
        string pingArgs;
        if (isWindows) pingArgs = "-n 1 -w " + timeoutMs.ToString(CultureInfo.InvariantCulture) + " " + QuotePingHost(host);
        else if (IsDarwinPlatform()) pingArgs = "-c 1 -t " + seconds.ToString(CultureInfo.InvariantCulture) + " " + QuotePingHost(host);
        else pingArgs = "-c 1 -W " + seconds.ToString(CultureInfo.InvariantCulture) + " " + QuotePingHost(host);

        Process proc = null;
        Thread tOut = null;
        Thread tErr = null;
        PingCapture capture = new PingCapture(16384);
        bool started = false;
        bool timedOut = false;
        bool haveExit = false;
        int exitCode = -1;
        bool pingFailed = false;
        string pingFailedMsg = "";
        try
        {
            try
            {
                ProcessStartInfo psi = new ProcessStartInfo();
                psi.FileName = "ping";
                psi.Arguments = pingArgs;
                psi.UseShellExecute = false;
                psi.CreateNoWindow = true;
                psi.RedirectStandardInput = true;
                psi.RedirectStandardOutput = true;
                psi.RedirectStandardError = true;
                proc = new Process();
                proc.StartInfo = psi;
                proc.Start();
                started = true;
                try { proc.StandardInput.Close(); } catch (Exception) { }
                PingPipeReader outReader = new PingPipeReader(proc.StandardOutput, capture);
                PingPipeReader errReader = new PingPipeReader(proc.StandardError, capture);
                tOut = new Thread(new ThreadStart(outReader.Pump));
                tErr = new Thread(new ThreadStart(errReader.Pump));
                tOut.IsBackground = true;
                tErr.IsBackground = true;
                tOut.Start();
                tErr.Start();
                bool exited = proc.WaitForExit(timeoutMs);
                if (!exited)
                {
                    timedOut = true;
                    try { proc.Kill(); } catch (Exception) { }
                    try { proc.WaitForExit(350); } catch (Exception) { }
                }
                else
                {
                    try { exitCode = proc.ExitCode; haveExit = true; } catch (Exception) { }
                }
                if (tOut != null) { try { tOut.Join(600); } catch (Exception) { } }
                if (tErr != null) { try { tErr.Join(600); } catch (Exception) { } }
            }
            catch (Exception ex)
            {
                if (started)
                {
                    pingFailed = true;
                    pingFailedMsg = Cap(ex.Message.Length > 0 ? ex.Message : ex.GetType().Name, 500);
                }
            }
            if (!started)
            {
                return IcmpDotNetPingFallback(host, timeoutMs, t0);
            }
            string output = capture.GetText().Trim();
            bool outputTruncated = false;
            if (output.Length > 2000)
            {
                output = output.Substring(0, 2000);
                outputTruncated = true;
            }
            string lower = output.ToLowerInvariant();
            if (!pingFailed && !timedOut && PingCommandUnavailable(true, timedOut, haveExit, exitCode, lower))
            {
                return IcmpDotNetPingFallback(host, timeoutMs, t0);
            }
            long elapsed = NowMs() - t0;
            if (pingFailed)
            {
                return IcmpJson(host, "error", false, "system_ping", "", false, -1, false, elapsed, elapsed, "ping_failed", pingFailedMsg);
            }
            if (!timedOut && PingResponseSucceeded(haveExit, exitCode, lower))
            {
                return IcmpJson(host, "reachable", true, "system_ping", output, outputTruncated,
                    exitCode, haveExit && !timedOut, elapsed, elapsed, "", "");
            }
            if (timedOut)
            {
                return IcmpJson(host, "timeout", false, "system_ping", output, outputTruncated,
                    exitCode, false, elapsed, elapsed, "timeout", "ping did not complete within " + timeoutMs + " ms");
            }
            if (PingResolveFailure(lower) || HostUnresolvable(host))
            {
                string msg = output.Length > 0 ? Cap(output, 400) : "host could not be resolved";
                return IcmpJson(host, "resolve_failed", false, "system_ping", output, outputTruncated,
                    exitCode, haveExit, elapsed, elapsed, "resolve_failed", msg);
            }
            string failMsg = output.Length > 0 ? Cap(output, 400) : (haveExit ? "ping exit code " + exitCode.ToString(CultureInfo.InvariantCulture) : "ping failed");
            return IcmpJson(host, "unreachable", false, "system_ping", output, outputTruncated,
                exitCode, haveExit, elapsed, elapsed, "unreachable", failMsg);
        }
        finally
        {
            if (proc != null)
            {
                try { if (!proc.HasExited) proc.Kill(); } catch (Exception) { }
                try { proc.Close(); } catch (Exception) { }
            }
        }
    }

    private static bool PingCommandUnavailable(bool started, bool timedOut, bool haveExit, int exitCode, string lower)
    {
        if (!started) return true;
        if (timedOut) return false;
        if (haveExit && exitCode == 127) return true;
        if (haveExit && Path.DirectorySeparatorChar == '\\' && exitCode == 9009) return true;
        if (lower.IndexOf("ttl=") >= 0 || lower.IndexOf("bytes from") >= 0) return false;
        if (lower.IndexOf("not recognized") >= 0 || lower.IndexOf("command not found") >= 0
            || lower.IndexOf("no such file or directory") >= 0) return true;
        if (lower.IndexOf("ping: not found") >= 0 || lower.IndexOf("ping.exe: not found") >= 0
            || lower.IndexOf("ping not found") >= 0) return true;
        return false;
    }

    private static bool PingResponseSucceeded(bool haveExit, int exitCode, string lower)
    {
        if (lower.IndexOf("ttl=") >= 0 || lower.IndexOf("bytes from") >= 0) return true;
        if (haveExit && exitCode == 0)
        {
            if (lower.IndexOf("unreachable") >= 0) return false;
            if (lower.IndexOf("100% packet loss") >= 0) return false;
            if (lower.IndexOf("100% loss") >= 0) return false;
            return true;
        }
        return false;
    }

    private static bool PingResolveFailure(string lower)
    {
        if (lower == null) return false;
        string[] markers = new string[]
        {
            "unknown host", "cannot resolve", "name or service not known", "nodename nor servname",
            "could not find host", "no such host", "temporary failure in name resolution",
            "unable to resolve", "bad address"
        };
        for (int i = 0; i < markers.Length; i++)
        {
            if (lower.IndexOf(markers[i]) >= 0) return true;
        }
        return false;
    }

    private static bool HostUnresolvable(string host)
    {
        try
        {
            IPAddress[] addrs = Dns.GetHostAddresses(host);
            return addrs == null || addrs.Length == 0;
        }
        catch (Exception) { return true; }
    }

    private static string IcmpDotNetPingFallback(string host, int timeoutMs, long overallT0)
    {
        long fbStart = NowMs();
        string method = "dotnet_ping";
        try
        {
            using (System.Net.NetworkInformation.Ping ping = new System.Net.NetworkInformation.Ping())
            {
                System.Net.NetworkInformation.PingReply reply = ping.Send(host, timeoutMs);
                long latency = NowMs() - fbStart;
                long duration = NowMs() - overallT0;
                if (reply != null && reply.Status == System.Net.NetworkInformation.IPStatus.Success)
                {
                    return IcmpJson(host, "reachable", true, method, "", false, 0, false, latency, duration, "", "");
                }
                if (reply != null && reply.Status == System.Net.NetworkInformation.IPStatus.TimedOut)
                {
                    return IcmpJson(host, "timeout", false, method, "", false, 0, false, latency, duration,
                        "timeout", "ping did not complete within " + timeoutMs + " ms");
                }
                string st = reply != null ? reply.Status.ToString() : "no reply";
                return IcmpJson(host, "unreachable", false, method, "", false, 0, false, latency, duration,
                    "unreachable", "ping status " + st);
            }
        }
        catch (Exception ex)
        {
            long latency = NowMs() - fbStart;
            long duration = NowMs() - overallT0;
            string low = ex.Message == null ? "" : ex.Message.ToLowerInvariant();
            bool resolveFail = PingResolveFailure(low);
            Exception cur = ex;
            while (cur != null && !resolveFail)
            {
                SocketException se = cur as SocketException;
                if (se != null && (se.SocketErrorCode == SocketError.HostNotFound || se.SocketErrorCode == SocketError.NoData)) resolveFail = true;
                string curMsg = cur.Message == null ? "" : cur.Message.ToLowerInvariant();
                if (PingResolveFailure(curMsg)) resolveFail = true;
                cur = cur.InnerException;
            }
            if (resolveFail)
            {
                string msg = ex.Message.Length > 0 ? Cap(ex.Message, 500) : "host could not be resolved";
                return IcmpJson(host, "resolve_failed", false, method, "", false, 0, false, latency, duration, "resolve_failed", msg);
            }
            if (low.IndexOf("timed out") >= 0 || low.IndexOf("timeout") >= 0)
            {
                return IcmpJson(host, "timeout", false, method, "", false, 0, false, latency, duration,
                    "timeout", "ping did not complete within " + timeoutMs + " ms");
            }
            string errText = Cap(ex.Message.Length > 0 ? ex.Message : ex.GetType().Name, 500);
            return IcmpJson(host, "error", false, method, "", false, 0, false, latency, duration, "probe_failed", errText);
        }
    }

    private static string IcmpJson(string host, string status, bool reachable, string method,
                                   string output, bool outputTruncated, int exitCode, bool includeExit,
                                   long latencyMs, long durationMs, string errCode, string errMsg)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"icmp_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"status\":"); Json.Str(sb, status);
        sb.Append(",\"reachable\":").Append(reachable ? "true" : "false");
        sb.Append(",\"method\":"); Json.Str(sb, method);
        sb.Append(",\"output\":"); Json.Str(sb, output);
        sb.Append(",\"output_truncated\":").Append(outputTruncated ? "true" : "false");
        if (includeExit) sb.Append(",\"exit_code\":").Append(exitCode);
        sb.Append(",\"latency_ms\":").Append(latencyMs);
        sb.Append(",\"duration_ms\":").Append(durationMs);
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append("}");
        return sb.ToString();
    }

    private static string FormatGuid(byte[] b)
    {
        if (b.Length < 16) return "";
        string h = Hex(b, 0, 16);
        string d1 = h.Substring(6, 2) + h.Substring(4, 2) + h.Substring(2, 2) + h.Substring(0, 2);
        string d2 = h.Substring(10, 2) + h.Substring(8, 2);
        string d3 = h.Substring(14, 2) + h.Substring(12, 2);
        string d4 = h.Substring(16, 4);
        string d5 = h.Substring(20, 12);
        return (d1 + "-" + d2 + "-" + d3 + "-" + d4 + "-" + d5).ToUpperInvariant();
    }

    private static string FiletimeToIso(byte[] b, int off)
    {
        if (b.Length < off + 8) return "";
        long ft = (long)U32Le(b, off) | ((long)U32Le(b, off + 4) << 32);
        try
        {
            DateTime dt = DateTime.FromFileTimeUtc(ft);
            return dt.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", CultureInfo.InvariantCulture);
        }
        catch (Exception) { return ""; }
    }

    private static byte[] Smb2NegotiateRequest()
    {
        byte[] body = new byte[44];
        W16Le(body, 0, 36); W16Le(body, 2, 4); W16Le(body, 4, 1);
        for (int i = 0; i < 16; i++) body[8 + i] = (byte)('G' + (i % 10));
        W16Le(body, 36, 0x0202); W16Le(body, 38, 0x0210); W16Le(body, 40, 0x0300); W16Le(body, 42, 0x0302);
        byte[] header = new byte[64];
        header[0] = 0xfe; header[1] = (byte)'S'; header[2] = (byte)'M'; header[3] = (byte)'B';
        W16Le(header, 4, 64); W16Le(header, 14, 1);
        return NetbiosFrame(Cat(header, body));
    }

    private static byte[] Smb1Header(int cmd, uint status, int flags, int flags2, int tid, int uid, int mid)
    {
        byte[] h = new byte[32];
        h[0] = 0xff; h[1] = (byte)'S'; h[2] = (byte)'M'; h[3] = (byte)'B';
        h[4] = (byte)cmd;
        W32Le(h, 5, status);
        h[9] = (byte)flags;
        W16Le(h, 10, flags2);
        W16Le(h, 24, tid); W16Le(h, 28, uid); W16Le(h, 30, mid);
        return h;
    }

    private static byte[] Smb1NegotiateRequest(int mid)
    {
        byte[] d1 = Latin1Bytes("\x02NT LM 0.12\x00");
        byte[] d2 = Latin1Bytes("\x02LANMAN2.1\x00");
        byte[] dialects = Cat(d1, d2);
        byte[] h = Smb1Header(0x72, 0, 0x18, 0xc853, 0, 0, mid);
        return NetbiosFrame(Cat(h, new byte[] { 0 }, Le16Bytes(dialects.Length), dialects));
    }

    private static string DialectName(int id)
    {
        if (id == 0x0202) return "SMB 2.0.2";
        if (id == 0x0210) return "SMB 2.1";
        if (id == 0x0300) return "SMB 3.0";
        if (id == 0x0302) return "SMB 3.0.2";
        if (id == 0x0311) return "SMB 3.1.1";
        if (id == 0x02ff) return "SMB 2.???";
        return "0x" + id.ToString("x4", CultureInfo.InvariantCulture);
    }

    private class Smb1NegInfo
    {
        public uint Status;
        public int DialectIndex = -1;
        public int SecurityMode;
        public uint Capabilities;
        public string ServerTime = "";
    }

    private static Smb1NegInfo ParseSmb1Negotiate(byte[] payload)
    {
        if (payload.Length < 33 || payload[0] != 0xff || payload[1] != (byte)'S' || payload[2] != (byte)'M' || payload[3] != (byte)'B') return null;
        if (payload[4] != 0x72) return null;
        Smb1NegInfo info = new Smb1NegInfo();
        info.Status = U32Le(payload, 5);
        if (payload.Length >= 67 && payload[32] == 17)
        {
            int p = 33;
            info.DialectIndex = U16Le(payload, p);
            info.SecurityMode = U16Le(payload, p + 2);
            info.Capabilities = U32Le(payload, p + 18);
            info.ServerTime = FiletimeToIso(payload, p + 22);
        }
        return info;
    }

    private static string HandleSmbProbe(Dictionary<string, byte[]> args)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 445);
        int timeout = Math.Max(100, Math.Min(15000, ArgInt(args, "t", 3000)));
        StringBuilder ev = new StringBuilder();
        string status = "error";
        string version = ""; string dialect = ""; int dialectId = 0; uint smbStatus = 0; string smbStatusHex = "";
        bool sigEn = false; bool sigReq = false;
        string guid = ""; uint caps = 0; uint maxTrans = 0; uint maxRead = 0; uint maxWrite = 0; string serverTime = ""; string secBlobHex = "";
        byte[] req2 = Smb2NegotiateRequest();
        byte[] resp2 = null;
        string lastCode = ""; string lastMsg = "";
        Socket sock = null;
        try
        {
            sock = ConnectTcp(host, port, timeout);
            sock.Send(req2);
            string rcode; string rmsg;
            resp2 = ReadNetbiosFrame(sock, NowMs() + timeout, out rcode, out rmsg);
            if (resp2 != null && resp2.Length >= 4 + 64)
            {
                byte[] payload = Slice(resp2, 4, resp2.Length - 4);
                if (payload[0] == 0xfe && payload[1] == (byte)'S' && payload[2] == (byte)'M' && payload[3] == (byte)'B')
                {
                    smbStatus = U32Le(payload, 8);
                    smbStatusHex = "0x" + smbStatus.ToString("x8", CultureInfo.InvariantCulture);
                    if (payload.Length >= 128)
                    {
                        byte[] body = Slice(payload, 64, payload.Length - 64);
                        if (U16Le(body, 0) == 65)
                        {
                            int secMode = U16Le(body, 2);
                            sigEn = (secMode & 1) != 0; sigReq = (secMode & 2) != 0;
                            dialectId = U16Le(body, 4); dialect = DialectName(dialectId);
                            guid = FormatGuid(Slice(body, 8, 16));
                            caps = U32Le(body, 24); maxTrans = U32Le(body, 28); maxRead = U32Le(body, 32); maxWrite = U32Le(body, 36);
                            serverTime = FiletimeToIso(body, 40);
                            int secOff = U16Le(body, 56); int secLen = U16Le(body, 58);
                            if (secOff >= 64 && secLen > 0 && secOff + secLen <= payload.Length) secBlobHex = Hex(payload, secOff, secLen);
                        }
                    }
                    version = dialectId >= 0x0300 ? "SMB3" : "SMB2";
                    status = smbStatus == 0 ? "ok" : "no_smb";
                    AppendEv(ev, "SMB2 NEGOTIATE status=" + smbStatusHex);
                    if (dialect.Length > 0) AppendEv(ev, "dialect=" + dialect);
                    AppendEv(ev, "signing_enabled=" + (sigEn ? "true" : "false"));
                    AppendEv(ev, "signing_required=" + (sigReq ? "true" : "false"));
                    if (secBlobHex.Length > 0) AppendEv(ev, "security_blob_bytes=" + (secBlobHex.Length / 2).ToString(CultureInfo.InvariantCulture));
                    if (status == "ok")
                    {
                        return SmbResultJson("smb_probe", host, port, status, sigEn, sigReq, ev, sw.ElapsedMilliseconds, Hex(req2), Hex(resp2),
                            version, dialect, dialectId, smbStatus, smbStatusHex, guid, caps, maxTrans, maxRead, maxWrite, serverTime, secBlobHex, "", "");
                    }
                }
            }
            else if (resp2 == null) { lastCode = rcode; lastMsg = rmsg; }
        }
        catch (ReconErr err)
        {
            if (err.Code == "net_disabled") throw;
            lastCode = err.Code; lastMsg = err.Message;
        }
        catch (Exception ex)
        {
            lastCode = IsTimeout(ex) ? "timeout" : "error"; lastMsg = ex.Message;
        }
        finally { if (sock != null) try { sock.Close(); } catch (Exception) { } }
        if (lastCode.Length == 0)
        {
            byte[] req1 = Smb1NegotiateRequest(1);
            Socket sock1 = null;
            try
            {
                sock1 = ConnectTcp(host, port, timeout);
                sock1.Send(req1);
                string rc; string rm;
                byte[] resp1 = ReadNetbiosFrame(sock1, NowMs() + timeout, out rc, out rm);
                if (resp1 != null)
                {
                    Smb1NegInfo p1 = ParseSmb1Negotiate(Slice(resp1, 4, resp1.Length - 4));
                    if (p1 != null)
                    {
                        string statusHex = "0x" + p1.Status.ToString("x8", CultureInfo.InvariantCulture);
                        status = p1.Status == 0 ? "ok" : "no_smb";
                        sigEn = (p1.SecurityMode & 1) != 0; sigReq = (p1.SecurityMode & 2) != 0;
                        AppendEv(ev, "SMB1 NEGOTIATE status=" + statusHex);
                        AppendEv(ev, "dialect_index=" + p1.DialectIndex.ToString(CultureInfo.InvariantCulture));
                        return SmbResultJson("smb_probe", host, port, status, sigEn, sigReq, ev, sw.ElapsedMilliseconds, Hex(req1), Hex(resp1),
                            "SMB1", "NT LM 0.12", 0x0101, p1.Status, statusHex, "", p1.Capabilities, 0, 0, 0, p1.ServerTime, "", "", "");
                    }
                    status = "no_smb";
                    AppendEv(ev, "service responded but did not return an SMB negotiate response");
                }
                else { lastCode = rc; lastMsg = rm; }
            }
            catch (ReconErr err)
            {
                if (err.Code == "net_disabled") throw;
                lastCode = err.Code; lastMsg = err.Message;
            }
            catch (Exception ex)
            {
                lastCode = IsTimeout(ex) ? "timeout" : "error"; lastMsg = ex.Message;
            }
            finally { if (sock1 != null) try { sock1.Close(); } catch (Exception) { } }
        }
        string errCode = ""; string errMsg = "";
        if (lastCode.Length > 0)
        {
            if (lastCode == "timeout") { status = "timeout"; errCode = "timeout"; }
            else if (lastCode == "refused") { status = "refused"; errCode = "connection_refused"; }
            else { status = "error"; errCode = "socket_error"; }
            errMsg = lastMsg;
        }
        return SmbResultJson("smb_probe", host, port, status, sigEn, sigReq, ev, sw.ElapsedMilliseconds, Hex(req2), resp2 == null ? "" : Hex(resp2),
            version, dialect, dialectId, smbStatus, smbStatusHex, guid, caps, maxTrans, maxRead, maxWrite, serverTime, secBlobHex, errCode, errMsg);
    }

    private static string SmbResultJson(string action, string host, int port, string status, bool sigEn, bool sigReq, StringBuilder ev, long durationMs,
        string reqHex, string respHex, string version, string dialect, int dialectId, uint smbStatus, string smbStatusHex, string guid,
        uint caps, uint maxTrans, uint maxRead, uint maxWrite, string serverTime, string secBlobHex, string errCode, string errMsg)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":"); Json.Str(sb, action);
        sb.Append(",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, status);
        sb.Append(",\"request_hex\":"); Json.Str(sb, reqHex);
        sb.Append(",\"response_hex\":"); Json.Str(sb, respHex);
        if (version.Length > 0)
        {
            sb.Append(",\"smb_version\":"); Json.Str(sb, version);
            sb.Append(",\"dialect\":"); Json.Str(sb, dialect);
            sb.Append(",\"dialect_id\":").Append(dialectId);
            sb.Append(",\"smb_status\":").Append(smbStatus);
            sb.Append(",\"smb_status_hex\":"); Json.Str(sb, smbStatusHex);
            sb.Append(",\"server_guid\":"); Json.Str(sb, guid);
            sb.Append(",\"capabilities\":").Append(caps);
            sb.Append(",\"max_transact_size\":").Append(maxTrans);
            sb.Append(",\"max_read_size\":").Append(maxRead);
            sb.Append(",\"max_write_size\":").Append(maxWrite);
            sb.Append(",\"server_time\":"); Json.Str(sb, serverTime);
            sb.Append(",\"security_blob_hex\":"); Json.Str(sb, secBlobHex);
        }
        sb.Append(",\"signing_enabled\":").Append(sigEn ? "true" : "false");
        sb.Append(",\"signing_required\":").Append(sigReq ? "true" : "false");
        sb.Append(",\"evidence\":"); Json.StrLines(sb, ev.ToString());
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append(",\"duration_ms\":").Append(durationMs).Append("}");
        return sb.ToString();
    }

    private static void AppendEv(StringBuilder ev, string s)
    {
        if (ev.Length > 0) ev.Append('\n');
        ev.Append(s);
    }

    private static byte[] BuildNbstatQuery(int tid)
    {
        MemoryStream ms = new MemoryStream();
        ms.WriteByte((byte)((tid >> 8) & 0xff)); ms.WriteByte((byte)(tid & 0xff));
        ms.WriteByte(0); ms.WriteByte(0);
        ms.WriteByte(0); ms.WriteByte(1);
        ms.Write(new byte[6], 0, 6);
        ms.WriteByte(32);
        byte[] name16 = new byte[16]; name16[0] = 0x2a;
        for (int i = 0; i < 16; i++) { int b = name16[i]; ms.WriteByte((byte)(0x41 + ((b >> 4) & 0x0f))); ms.WriteByte((byte)(0x41 + (b & 0x0f))); }
        ms.WriteByte(0);
        ms.WriteByte(0); ms.WriteByte(0x21); ms.WriteByte(0); ms.WriteByte(1);
        return ms.ToArray();
    }

    private static string HandleNetbiosProbe(Dictionary<string, byte[]> args)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 137);
        int timeout = Math.Max(100, Math.Min(15000, ArgInt(args, "t", 2500)));
        int tid = Rnd.Next(0, 65536);
        byte[] query = BuildNbstatQuery(tid);
        UdpOutcome u = UdpExchange(host, port, query, timeout, true);
        if (u.Status == "error" && u.ErrorCode == "net_disabled") throw new ReconErr("net_disabled", u.ErrorMessage);
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"netbios_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"request_hex\":"); Json.Str(sb, Hex(query));
        string status = "error"; string errCode = ""; string errMsg = "";
        string namesJson = "[]"; int nameCount = 0; string mac = ""; string primary = ""; string workgroup = "";
        string flagsStr = ""; string tidStr = ""; string sourceIp = ""; List<uint> stats = new List<uint>();
        if (u.Status == "responded")
        {
            try
            {
                byte[] buf = u.Data;
                if (buf.Length < 12) throw new Exception("NetBIOS response too short");
                int rtid = U16Be(buf, 0); int flags = U16Be(buf, 2); int qd = U16Be(buf, 4); int an = U16Be(buf, 6);
                if ((flags & 0x8000) == 0) throw new Exception("NetBIOS packet is not a response");
                if (rtid != tid) throw new Exception("NetBIOS transaction id mismatch");
                if (an < 1) throw new Exception("NetBIOS response contains no answers");
                int off = 12;
                for (int i = 0; i < qd; i++) { int nx; ReadDnsName(buf, off, out nx); off = nx + 4; }
                StringBuilder namesSb = new StringBuilder();
                int count = 0;
                for (int i = 0; i < an; i++)
                {
                    int nx; ReadDnsName(buf, off, out nx); off = nx;
                    if (off + 10 > buf.Length) throw new Exception("truncated NetBIOS answer");
                    int type = U16Be(buf, off); int cls = U16Be(buf, off + 2); int rdlen = U16Be(buf, off + 8);
                    off += 10;
                    if (off + rdlen > buf.Length) throw new Exception("truncated NetBIOS rdata");
                    if (type == 0x21 && cls == 1 && rdlen >= 1)
                    {
                        int p = off;
                        int ncount = buf[p++];
                        for (int n = 0; n < ncount; n++)
                        {
                            if (p + 18 > off + rdlen) break;
                            string rawName = Latin1String(buf, p, 15).TrimEnd('\0', ' ');
                            int suffix = buf[p + 15];
                            int nflags = U16Be(buf, p + 16);
                            bool group = (nflags & 0x8000) != 0;
                            if (count > 0) namesSb.Append(',');
                            namesSb.Append("{\"name\":"); Json.Str(namesSb, rawName);
                            namesSb.Append(",\"suffix\":").Append(suffix);
                            namesSb.Append(",\"flags\":").Append(nflags);
                            namesSb.Append(",\"group\":").Append(group ? "true" : "false").Append("}");
                            if (primary.Length == 0 && !group && suffix == 0) primary = rawName;
                            if (workgroup.Length == 0 && group && suffix == 0) workgroup = rawName;
                            if (primary.Length == 0 && !group) primary = rawName;
                            if (workgroup.Length == 0 && group) workgroup = rawName;
                            count++;
                            p += 18;
                        }
                        if (p + 6 <= off + rdlen)
                        {
                            byte[] macB = Slice(buf, p, 6); p += 6;
                            StringBuilder msb = new StringBuilder();
                            for (int mi = 0; mi < 6; mi++) { if (mi > 0) msb.Append(':'); msb.Append(macB[mi].ToString("x2", CultureInfo.InvariantCulture)); }
                            mac = msb.ToString();
                            while (p + 4 <= off + rdlen) { stats.Add(U32Be(buf, p)); p += 4; }
                        }
                    }
                    off += rdlen;
                }
                namesJson = count == 0 ? "[]" : "[" + namesSb.ToString() + "]";
                nameCount = count; flagsStr = flags.ToString(CultureInfo.InvariantCulture); tidStr = rtid.ToString(CultureInfo.InvariantCulture);
                sourceIp = u.Source;
                status = "ok";
            }
            catch (Exception ex) { status = "error"; errCode = "netbios_error"; errMsg = ex.Message; }
        }
        else if (u.Status == "no_response") { status = "timeout"; errCode = "timeout"; errMsg = "NetBIOS node status query timed out"; }
        else
        {
            status = "error";
            errCode = (u.ErrorCode == "port_unreachable" || u.ErrorCode == "resolve_failed") ? u.ErrorCode : "netbios_error";
            errMsg = u.ErrorMessage;
        }
        sb.Append(",\"response_hex\":"); Json.Str(sb, u.Status == "responded" ? Hex(u.Data) : "");
        sb.Append(",\"status\":"); Json.Str(sb, status);
        sb.Append(",\"name_count\":").Append(nameCount);
        sb.Append(",\"names\":").Append(namesJson);
        if (tidStr.Length > 0) sb.Append(",\"transaction_id\":").Append(tidStr);
        if (flagsStr.Length > 0) sb.Append(",\"flags\":").Append(flagsStr);
        if (mac.Length > 0) { sb.Append(",\"mac_address\":"); Json.Str(sb, mac); }
        if (stats.Count > 0)
        {
            sb.Append(",\"statistics\":[");
            for (int i = 0; i < stats.Count; i++) { if (i > 0) sb.Append(','); sb.Append(stats[i]); }
            sb.Append("]");
        }
        if (primary.Length > 0) { sb.Append(",\"netbios_name\":"); Json.Str(sb, primary); }
        if (workgroup.Length > 0) { sb.Append(",\"workgroup\":"); Json.Str(sb, workgroup); }
        if (sourceIp.Length > 0)
        {
            string ipOnly = sourceIp;
            int colon = ipOnly.LastIndexOf(':');
            if (colon > 0 && ipOnly.IndexOf(':') == colon) ipOnly = ipOnly.Substring(0, colon);
            sb.Append(",\"source_ip\":"); Json.Str(sb, ipOnly);
        }
        sb.Append(",\"evidence\":[");
        if (status == "ok")
        {
            List<string> evs = new List<string>();
            evs.Add("nbstat_names=" + nameCount.ToString(CultureInfo.InvariantCulture));
            if (primary.Length > 0) evs.Add("netbios_name=" + primary);
            if (workgroup.Length > 0) evs.Add("workgroup=" + workgroup);
            if (mac.Length > 0) evs.Add("mac_address=" + mac);
            for (int i = 0; i < evs.Count; i++) { if (i > 0) sb.Append(','); Json.Str(sb, evs[i]); }
        }
        sb.Append("]");
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append(",\"duration_ms\":").Append(sw.ElapsedMilliseconds).Append("}");
        return sb.ToString();
    }

    private static byte[] UuidBytes(string uuid)
    {
        byte[] raw = HexDecode(uuid.Replace("-", ""));
        byte[] o = new byte[16];
        o[0] = raw[3]; o[1] = raw[2]; o[2] = raw[1]; o[3] = raw[0];
        o[4] = raw[5]; o[5] = raw[4]; o[6] = raw[7]; o[7] = raw[6];
        for (int i = 8; i < 16; i++) o[i] = raw[i];
        return o;
    }

    private static int IndexOfBytes(byte[] hay, byte[] needle, int from)
    {
        if (needle.Length == 0) return from;
        for (int i = Math.Max(0, from); i <= hay.Length - needle.Length; i++)
        {
            bool ok = true;
            for (int j = 0; j < needle.Length; j++) if (hay[i + j] != needle[j]) { ok = false; break; }
            if (ok) return i;
        }
        return -1;
    }

    private static byte[] OxidBindRequest()
    {
        byte[] oxid = UuidBytes("e1af8308-5d1f-11c9-91a4-08002b14a0fa");
        byte[] ndr = UuidBytes("8a885d04-1ceb-11c9-9fe8-08002b104860");
        byte[] body = new byte[56];
        W16Le(body, 0, 4280); W16Le(body, 2, 4280); W32Le(body, 4, 0);
        body[8] = 1;
        int p = 12;
        body[p + 2] = 1;
        Buffer.BlockCopy(oxid, 0, body, p + 4, 16);
        W32Le(body, p + 20, 3);
        Buffer.BlockCopy(ndr, 0, body, p + 24, 16);
        W32Le(body, p + 40, 2);
        int total = 16 + body.Length;
        byte[] pdu = new byte[total];
        pdu[0] = 5; pdu[2] = 0x0b; pdu[3] = 0x03; pdu[4] = 0x10;
        W16Le(pdu, 8, total); W32Le(pdu, 12, 1);
        Buffer.BlockCopy(body, 0, pdu, 16, body.Length);
        return pdu;
    }

    private static byte[] RpcRequest(uint assoc, int callId)
    {
        byte[] pdu = new byte[24];
        pdu[0] = 5; pdu[3] = 3; pdu[4] = 0x10;
        W16Le(pdu, 8, 24); W32Le(pdu, 12, (uint)callId);
        W16Le(pdu, 22, 5);
        return pdu;
    }

    private static string BindReason(int r)
    {
        if (r == 0) return "acceptance";
        if (r == 1) return "user_rejection";
        if (r == 2) return "provider_rejection";
        if (r == 3) return "negotiate_ack";
        if (r == 4) return "address_error";
        if (r == 5) return "protocol_version_mismatch";
        return "reason_" + r.ToString(CultureInfo.InvariantCulture);
    }

    private static string HandleOxidProbe(Dictionary<string, byte[]> args)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 135);
        int timeout = Math.Max(100, Math.Min(15000, ArgInt(args, "t", 3000)));
        byte[] bindReq = OxidBindRequest();
        StringBuilder ev = new StringBuilder();
        string status = "error"; string errCode = ""; string errMsg = "";
        int ackResult = 0; string reason = ""; string endpoint = ""; bool serverAlive = false; string respHex = "";
        Socket sock = null;
        try
        {
            sock = ConnectTcp(host, port, timeout);
            sock.Send(bindReq);
            long deadline = NowMs() + timeout;
            byte[] hdr = ReadExact(sock, 16, deadline);
            int fragLen = U16Le(hdr, 8);
            if (fragLen < 16 || fragLen > 65535) throw new Exception("invalid DCE/RPC fragment length");
            byte[] rest = fragLen > 16 ? ReadExact(sock, fragLen - 16, deadline) : new byte[0];
            byte[] bindResp = Cat(hdr, rest);
            respHex = Hex(bindResp);
            int ptype = bindResp[2];
            int ackReason = 0; uint assoc = 0;
            if (ptype == 0x0c)
            {
                if (bindResp.Length >= 26)
                {
                    assoc = U32Le(bindResp, 20);
                    int secLen = U16Le(bindResp, 24);
                    if (26 + secLen <= bindResp.Length) endpoint = Latin1String(bindResp, 26, secLen);
                }
                byte[] ndr = UuidBytes("8a885d04-1ceb-11c9-9fe8-08002b104860");
                int idx = IndexOfBytes(bindResp, ndr, 4);
                if (idx >= 4) { ackResult = U16Le(bindResp, idx - 4); ackReason = U16Le(bindResp, idx - 2); }
                else ackResult = 0xffff;
            }
            else if (ptype == 0x0d)
            {
                ackResult = 2;
                if (bindResp.Length >= 18) ackReason = U16Le(bindResp, 16);
            }
            else ackResult = 0xffff;
            reason = BindReason(ackReason);
            if (ptype != 0x0c || ackResult != 0)
            {
                status = "dcom_unavailable"; errCode = "bind_rejected"; errMsg = "DCE/RPC bind rejected: " + reason;
                AppendEv(ev, "bind_ack_result=" + ackResult.ToString(CultureInfo.InvariantCulture));
                AppendEv(ev, "bind_ack_reason=" + reason);
            }
            else
            {
                status = "ok";
                if (endpoint.Length == 0) endpoint = "ncacn_ip_tcp:" + host + "[" + port.ToString(CultureInfo.InvariantCulture) + "]";
                AppendEv(ev, "bind_ack=" + reason);
                AppendEv(ev, "endpoint=" + endpoint);
                byte[] aliveReq = RpcRequest(assoc, 2);
                sock.Send(aliveReq);
                try
                {
                    byte[] ah = ReadExact(sock, 16, deadline);
                    int alen = U16Le(ah, 8);
                    if (alen < 16 || alen > 65535) throw new Exception("invalid DCE/RPC fragment length");
                    byte[] abody = alen > 16 ? ReadExact(sock, alen - 16, deadline) : new byte[0];
                    byte[] aliveResp = Cat(ah, abody);
                    AppendEv(ev, "server_alive2_request_hex=" + Hex(aliveReq));
                    AppendEv(ev, "server_alive2_response_hex=" + Hex(aliveResp));
                    int apt = ah[2];
                    if (apt == 0x02) { serverAlive = true; AppendEv(ev, "server_alive2_response_bytes=" + aliveResp.Length.ToString(CultureInfo.InvariantCulture)); }
                    else if (apt == 0x03) AppendEv(ev, "server_alive2_fault_response=true");
                    else AppendEv(ev, "server_alive2_pdu_type=0x" + apt.ToString("x2", CultureInfo.InvariantCulture));
                }
                catch (Exception ex) { AppendEv(ev, "server_alive2_error=" + ex.Message); }
            }
        }
        catch (ReconErr err)
        {
            if (err.Code == "net_disabled") throw;
            status = err.Code == "refused" ? "refused" : "error";
            errCode = err.Code == "refused" ? "connection_refused" : "rpc_error";
            errMsg = err.Message;
        }
        catch (Exception ex)
        {
            if (IsTimeout(ex)) { status = "timeout"; errCode = "timeout"; }
            else { status = "error"; errCode = "rpc_error"; }
            errMsg = ex.Message;
        }
        finally { if (sock != null) try { sock.Close(); } catch (Exception) { } }
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"oxid_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, status);
        sb.Append(",\"interface_uuid\":\"e1af8308-5d1f-11c9-91a4-08002b14a0fa\",\"interface_version\":3");
        sb.Append(",\"request_hex\":"); Json.Str(sb, Hex(bindReq));
        sb.Append(",\"response_hex\":"); Json.Str(sb, respHex);
        sb.Append(",\"endpoint\":"); Json.Str(sb, endpoint);
        sb.Append(",\"binding_ack_result\":").Append(ackResult);
        sb.Append(",\"binding_ack_reason\":"); Json.Str(sb, reason);
        sb.Append(",\"server_alive\":").Append(serverAlive ? "true" : "false");
        sb.Append(",\"evidence\":"); Json.StrLines(sb, ev.ToString());
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append(",\"duration_ms\":").Append(sw.ElapsedMilliseconds).Append("}");
        return sb.ToString();
    }

    private static byte[] NtlmType1()
    {
        byte[] b = new byte[32];
        Buffer.BlockCopy(Latin1Bytes("NTLMSSP\0"), 0, b, 0, 8);
        W32Le(b, 8, 1); W32Le(b, 12, 0xe20882b7);
        return b;
    }

    private static byte[] NtlmType3(uint flags)
    {
        byte[] b = new byte[64];
        Buffer.BlockCopy(Latin1Bytes("NTLMSSP\0"), 0, b, 0, 8);
        W32Le(b, 8, 3);
        for (int i = 0; i < 5; i++) { int off = 12 + i * 8; W16Le(b, off, 0); W16Le(b, off + 2, 0); W32Le(b, off + 4, 64); }
        W32Le(b, 60, flags | 0x00008000u | 0x00000200u | 0x00000001u);
        return b;
    }

    private static byte[] SessionSetupRequest(int mid, byte[] blob)
    {
        byte[] words = new byte[24];
        words[0] = 0xff; W16Le(words, 2, 0); W16Le(words, 4, 4356); W16Le(words, 6, 50);
        W16Le(words, 14, blob.Length); W32Le(words, 20, 0x80000044u);
        byte[] h = Smb1Header(0x73, 0, 0x18, 0xc853, 0, 0, mid);
        return NetbiosFrame(Cat(h, new byte[] { 12 }, words, Le16Bytes(blob.Length), blob));
    }

    private static byte[] TreeConnectRequest(int mid, int uid, int tid, string host)
    {
        byte[] words = new byte[8]; words[0] = 0xff; W16Le(words, 6, 1);
        byte[] data = Latin1Bytes("\0\\\\" + host + "\\IPC$\0?????\0");
        byte[] h = Smb1Header(0x75, 0, 0x18, 0xc853, tid, uid, mid);
        return NetbiosFrame(Cat(h, new byte[] { 4 }, words, Le16Bytes(data.Length), data));
    }

    private static byte[] PeekTransRequest(int mid, int uid, int tid)
    {
        byte[] setup = new byte[] { 0x23, 0, 0, 0 };
        byte[] data = Latin1Bytes("\\PIPE\\\0");
        byte[] prms = new byte[4];
        byte[] words = new byte[28];
        int paramOffset = 32 + 1 + 32 + 2 + 1;
        int dataOffset = paramOffset + prms.Length;
        W16Le(words, 18, prms.Length); W16Le(words, 20, paramOffset); W16Le(words, 22, data.Length); W16Le(words, 24, dataOffset);
        words[26] = 2; words[27] = 0;
        byte[] h = Smb1Header(0x25, 0, 0x18, 0xc853, tid, uid, mid);
        byte[] bc = Le16Bytes(1 + prms.Length + data.Length);
        return NetbiosFrame(Cat(h, new byte[] { 16 }, words, setup, bc, new byte[] { 0 }, prms, data));
    }

    private static uint Smb1Status(byte[] frame)
    {
        if (frame.Length < 36) return 0xffffffffu;
        return U32Le(frame, 9);
    }
    private static int Smb1Uid(byte[] frame) { return frame.Length >= 36 ? U16Le(frame, 32) : 0; }
    private static int Smb1Tid(byte[] frame) { return frame.Length >= 36 ? U16Le(frame, 28) : 0; }

    private static byte[] Smb1SecurityBlob(byte[] frame)
    {
        if (frame.Length < 38) return new byte[0];
        byte[] p = Slice(frame, 4, frame.Length - 4);
        if (p.Length < 34) return new byte[0];
        int wc = p[32];
        int off = 33 + wc * 2;
        if (off + 2 > p.Length) return new byte[0];
        int byteCount = U16Le(p, off);
        off += 2;
        int blobLen = byteCount;
        if (wc >= 4 && 33 + 8 <= p.Length)
        {
            int declared = U16Le(p, 33 + 6);
            if (declared > 0) blobLen = declared;
        }
        if (blobLen > byteCount) blobLen = byteCount;
        if (off + blobLen > p.Length) blobLen = p.Length - off;
        if (blobLen < 0) return new byte[0];
        return Slice(p, off, blobLen);
    }

    private static long NtlmType2Flags(byte[] blob)
    {
        if (blob.Length < 32) return -1;
        if (Latin1String(blob, 0, 8) != "NTLMSSP\0") return -1;
        if (U32Le(blob, 8) != 2) return -1;
        return blob.Length >= 64 ? U32Le(blob, 60) : 0;
    }

    private static string NtStatusName(uint code)
    {
        if (code == 0) return "STATUS_SUCCESS";
        if (code == 0xc0000016) return "STATUS_MORE_PROCESSING_REQUIRED";
        if (code == 0xc0000022) return "STATUS_ACCESS_DENIED";
        if (code == 0xc0000008) return "STATUS_INVALID_HANDLE";
        if (code == 0xc0000205) return "STATUS_INSUFF_SERVER_RESOURCES";
        if (code == 0xc000006d) return "STATUS_LOGON_FAILURE";
        if (code == 0xc00000bb) return "STATUS_NOT_SUPPORTED";
        if (code == 0xc000000d) return "STATUS_INVALID_PARAMETER";
        return "NT_STATUS_0x" + code.ToString("x8", CultureInfo.InvariantCulture);
    }

    private static string HandleMs17Probe(Dictionary<string, byte[]> args)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string host = ArgStr(args, "h", "").Trim();
        int port = ArgInt(args, "p", 445);
        int timeout = Math.Max(200, Math.Min(15000, ArgInt(args, "t", 4000)));
        string status = "error"; bool vuln = false; bool accessDenied = false; uint ntStatus = 0; bool hasNtStatus = false;
        bool smb1Neg = false; bool sessionSetup = false; bool treeConnect = false; bool pipeProbe = false;
        List<string> frames = new List<string>(); List<string> evidence = new List<string>();
        string lastReqHex = ""; string lastRespHex = "";
        Socket sock = null;
        try
        {
            sock = ConnectTcp(host, port, timeout);
            long deadline = NowMs() + timeout;
            int uid = 0; int tid = 0; int mid = 1;
            byte[] negReq = Smb1NegotiateRequest(mid++);
            byte[] negFrame;
            uint negStatus = SendRecvSmb1(sock, negReq, deadline, "negotiate", frames, out negFrame, ref lastReqHex, ref lastRespHex);
            ntStatus = negStatus;
            hasNtStatus = true;
            Smb1NegInfo negInfo = ParseSmb1Negotiate(negFrame.Length > 4 ? Slice(negFrame, 4, negFrame.Length - 4) : new byte[0]);
            if (negStatus != 0 || negInfo == null)
            {
                bool disabled = ntStatusEq(negStatus, 0xc00000bb) || negFrame.Length < 8 || negFrame[4] != 0xff || negFrame[5] != (byte)'S' || negFrame[6] != (byte)'M' || negFrame[7] != (byte)'B';
                status = disabled ? "smb1_disabled" : "inconclusive";
                evidence.Add("SMB1 negotiate failed: " + NtStatusName(negStatus));
                if (disabled) evidence.Add("SMB1 dialect negotiation unavailable or rejected");
                return Ms17Json(host, port, status, vuln, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, "", "", sw.ElapsedMilliseconds);
            }
            smb1Neg = true;
            evidence.Add("SMB1 negotiate succeeded with dialect NT LM 0.12");
            byte[] ss1Req = SessionSetupRequest(mid++, NtlmType1());
            byte[] ss1Frame;
            uint ss1Status = SendRecvSmb1(sock, ss1Req, deadline, "session_setup_negotiate", frames, out ss1Frame, ref lastReqHex, ref lastRespHex);
            ntStatus = ss1Status;
            hasNtStatus = true;
            uid = Smb1Uid(ss1Frame);
            long type2Flags = NtlmType2Flags(Smb1SecurityBlob(ss1Frame));
            if (type2Flags < 0 || (ss1Status != 0 && !ntStatusEq(ss1Status, 0xc0000016)))
            {
                evidence.Add("NTLMSSP challenge unavailable or session setup rejected: " + NtStatusName(ss1Status));
                return Ms17Json(host, port, "inconclusive", false, false, hasNtStatus, ntStatus, smb1Neg, false, false, false, frames, evidence, Hex(ss1Req), Hex(ss1Frame), "", "", sw.ElapsedMilliseconds);
            }
            byte[] ss2Req = SessionSetupRequest(mid++, NtlmType3((uint)type2Flags));
            byte[] ss2Frame;
            uint ss2Status = SendRecvSmb1(sock, ss2Req, deadline, "session_setup_authenticate", frames, out ss2Frame, ref lastReqHex, ref lastRespHex);
            ntStatus = ss2Status;
            hasNtStatus = true;
            int newUid = Smb1Uid(ss2Frame);
            if (newUid != 0) uid = newUid;
            if (ss2Status != 0)
            {
                accessDenied = ntStatusEq(ss2Status, 0xc0000022);
                evidence.Add("anonymous NTLMSSP session setup failed: " + NtStatusName(ss2Status));
                return Ms17Json(host, port, "inconclusive", false, accessDenied, hasNtStatus, ntStatus, smb1Neg, false, false, false, frames, evidence, Hex(ss2Req), Hex(ss2Frame), "", "", sw.ElapsedMilliseconds);
            }
            sessionSetup = true;
            evidence.Add("anonymous NTLMSSP session established");
            byte[] tcReq = TreeConnectRequest(mid++, uid, 0, host);
            byte[] tcFrame;
            uint tcStatus = SendRecvSmb1(sock, tcReq, deadline, "tree_connect_ipc", frames, out tcFrame, ref lastReqHex, ref lastRespHex);
            ntStatus = tcStatus;
            hasNtStatus = true;
            tid = Smb1Tid(tcFrame);
            if (tcStatus != 0)
            {
                accessDenied = ntStatusEq(tcStatus, 0xc0000022);
                evidence.Add("IPC$ tree connect failed: " + NtStatusName(tcStatus));
                return Ms17Json(host, port, "inconclusive", false, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, false, false, frames, evidence, Hex(tcReq), Hex(tcFrame), "", "", sw.ElapsedMilliseconds);
            }
            treeConnect = true;
            evidence.Add("IPC$ tree connected");
            byte[] peekReq = PeekTransRequest(mid++, uid, tid);
            pipeProbe = true;
            byte[] peekFrame;
            uint peekStatus = SendRecvSmb1(sock, peekReq, deadline, "peek_named_pipe", frames, out peekFrame, ref lastReqHex, ref lastRespHex);
            ntStatus = peekStatus;
            hasNtStatus = true;
            if (ntStatusEq(peekStatus, 0xc0000205))
            {
                status = "vulnerable"; vuln = true;
                evidence.Add("PeekNamedPipe transaction returned STATUS_INSUFF_SERVER_RESOURCES (MS17-010 vulnerable response)");
            }
            else if (ntStatusEq(peekStatus, 0xc0000022))
            {
                status = "patched"; accessDenied = true;
                evidence.Add("PeekNamedPipe transaction returned STATUS_ACCESS_DENIED (MS17-010 patched response)");
            }
            else if (ntStatusEq(peekStatus, 0xc0000008))
            {
                status = "patched";
                evidence.Add("PeekNamedPipe transaction returned STATUS_INVALID_HANDLE (MS17-010 patched response)");
            }
            else
            {
                status = "inconclusive";
                evidence.Add("PeekNamedPipe transaction returned " + NtStatusName(peekStatus) + "; classification inconclusive");
            }
            return Ms17Json(host, port, status, vuln, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, "", "", sw.ElapsedMilliseconds);
        }
        catch (ReconErr err)
        {
            if (err.Code == "net_disabled") throw;
            return Ms17Error(host, port, err.Code, err.Message, frames, evidence, sw, lastReqHex, lastRespHex, hasNtStatus, ref ntStatus, ref vuln, ref accessDenied, ref smb1Neg, ref sessionSetup, ref treeConnect, ref pipeProbe);
        }
        catch (Exception ex)
        {
            string code = IsTimeout(ex) ? "timeout" : "error";
            return Ms17Error(host, port, code, ex.Message, frames, evidence, sw, lastReqHex, lastRespHex, hasNtStatus, ref ntStatus, ref vuln, ref accessDenied, ref smb1Neg, ref sessionSetup, ref treeConnect, ref pipeProbe);
        }
        finally { if (sock != null) try { sock.Close(); } catch (Exception) { } }
    }

    private static string Ms17Error(string host, int port, string code, string msg, List<string> frames, List<string> evidence, Stopwatch sw,
        string lastReqHex, string lastRespHex, bool hasNtStatus, ref uint ntStatus, ref bool vuln, ref bool accessDenied, ref bool smb1Neg, ref bool sessionSetup, ref bool treeConnect, ref bool pipeProbe)
    {
        evidence.Add("transport error: " + msg);
        if (frames.Count == 0)
        {
            string status = code == "refused" ? "refused" : (code == "timeout" ? "timeout" : "error");
            string errCode = code == "refused" ? "connection_refused"
                : (code == "timeout" ? "timeout"
                : (code == "resolve_failed" ? "resolve_failed" : "smb_error"));
            return Ms17Json(host, port, status, false, false, false, ntStatus, false, false, false, false, frames, evidence, lastReqHex, lastRespHex, errCode, msg, sw.ElapsedMilliseconds);
        }
        string st = code == "timeout" ? "timeout" : "inconclusive";
        string ec = code == "timeout" ? "timeout" : "smb_error";
        return Ms17Json(host, port, st, vuln, accessDenied, hasNtStatus, ntStatus, smb1Neg, sessionSetup, treeConnect, pipeProbe, frames, evidence, lastReqHex, lastRespHex, ec, msg, sw.ElapsedMilliseconds);
    }

    private static bool ntStatusEq(uint a, uint b) { return a == b; }

    private static uint SendRecvSmb1(Socket sock, byte[] req, long deadline, string step, List<string> frames, out byte[] frame, ref string lastReqHex, ref string lastRespHex)
    {
        sock.Send(req);
        lastReqHex = Hex(req);
        string code; string msg;
        frame = ReadNetbiosFrame(sock, deadline, out code, out msg);
        if (frame == null)
        {
            if (code == "timeout") throw new TimeoutErr(msg);
            throw new ClosedErr(msg);
        }
        lastRespHex = Hex(frame);
        uint st = Smb1Status(frame);
        string hexSt = "0x" + st.ToString("x8", CultureInfo.InvariantCulture);
        StringBuilder fsb = new StringBuilder();
        fsb.Append("{\"step\":"); Json.Str(fsb, step);
        fsb.Append(",\"request_hex\":"); Json.Str(fsb, Hex(req));
        fsb.Append(",\"response_hex\":"); Json.Str(fsb, Hex(frame));
        fsb.Append(",\"status\":").Append(st);
        fsb.Append(",\"status_hex\":"); Json.Str(fsb, hexSt);
        fsb.Append(",\"detail\":"); Json.Str(fsb, NtStatusName(st));
        fsb.Append("}");
        frames.Add(fsb.ToString());
        return st;
    }

    private static string Ms17Json(string host, int port, string status, bool vuln, bool accessDenied, bool hasNtStatus, uint ntStatus, bool smb1Neg, bool sessionSetup,
        bool treeConnect, bool pipeProbe, List<string> frames, List<string> evidence, string reqHex, string respHex, string errCode, string errMsg, long durationMs)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"action\":\"ms17_probe\",\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, status);
        if (hasNtStatus && status != "refused" && status != "timeout" && status != "error")
        {
            sb.Append(",\"vulnerable\":").Append(vuln ? "true" : "false");
        }
        sb.Append(",\"access_denied\":").Append(accessDenied ? "true" : "false");
        if (hasNtStatus)
        {
            sb.Append(",\"nt_status\":").Append(ntStatus);
            sb.Append(",\"nt_status_hex\":"); Json.Str(sb, "0x" + ntStatus.ToString("x8", CultureInfo.InvariantCulture));
            sb.Append(",\"nt_status_name\":"); Json.Str(sb, NtStatusName(ntStatus));
        }
        sb.Append(",\"smb1_negotiated\":").Append(smb1Neg ? "true" : "false");
        sb.Append(",\"session_setup\":").Append(sessionSetup ? "true" : "false");
        sb.Append(",\"tree_connect\":").Append(treeConnect ? "true" : "false");
        sb.Append(",\"pipe_probe_sent\":").Append(pipeProbe ? "true" : "false");
        sb.Append(",\"request_hex\":"); Json.Str(sb, reqHex);
        sb.Append(",\"response_hex\":"); Json.Str(sb, respHex);
        sb.Append(",\"frames\":[");
        for (int i = 0; i < frames.Count; i++) { if (i > 0) sb.Append(','); sb.Append(frames[i]); }
        sb.Append("],\"evidence\":[");
        for (int i = 0; i < evidence.Count; i++) { if (i > 0) sb.Append(','); Json.Str(sb, evidence[i]); }
        sb.Append("]");
        if (errCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errCode); }
        if (errMsg.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errMsg); }
        sb.Append(",\"duration_ms\":").Append(durationMs).Append("}");
        return sb.ToString();
    }

    private static long NowMs() { return DateTime.UtcNow.Ticks / 10000; }

    internal static string BridgeRun(string action, string argsJson)
    {
        try
        {
            Dictionary<string, string> flat = ParseFlatJsonObject(argsJson);
            if (flat == null) return "ok=0\nerror_code=invalid_args\nerror_message=args must be a JSON object";
            Dictionary<string, byte[]> args = new Dictionary<string, byte[]>();
            foreach (KeyValuePair<string, string> kv in flat) args[kv.Key] = Encoding.UTF8.GetBytes(kv.Value ?? "");
            if (action == "_port_scan_enhance")
            {
                return PortScanEnhanceBridge(flat);
            }
            string act = action.Length > 0 ? action : ArgStr(args, "a", "");
            string result;
            if (act == "dns_query") result = HandleDnsQuery(args);
            else if (act == "dns_bulk") result = HandleDnsBulk(args);
            else if (act == "udp_probe") result = HandleUdpProbe(args);
            else if (act == "tcp_probe") result = HandleTcpProbe(args);
            else if (act == "icmp_probe") result = HandleIcmpProbe(args);
            else if (act == "smb_probe") result = HandleSmbProbe(args);
            else if (act == "netbios_probe") result = HandleNetbiosProbe(args);
            else if (act == "oxid_probe") result = HandleOxidProbe(args);
            else if (act == "ms17_probe") result = HandleMs17Probe(args);
            else return "ok=0\nerror_code=invalid_action\nerror_message=unsupported action";
            return "ok=1\nresult=" + result;
        }
        catch (ReconErr err)
        {
            return "ok=0\nerror_code=" + SafeLine(err.Code) + "\nerror_message=" + SafeLine(err.Message);
        }
        catch (Exception ex)
        {
            return "ok=0\nerror_code=recon_failed\nerror_message=" + SafeLine(ex.GetType().Name + ": " + ex.Message);
        }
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
                if (token == "null") val = "";
                else val = token;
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

    private static List<int> ParseCsvPorts(string raw)
    {
        List<int> ports = new List<int>();
        if (raw == null) return ports;
        string[] parts = raw.Split(new char[] { ',', ';', ' ', '\t', '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        foreach (string p in parts)
        {
            int v;
            if (int.TryParse(p, NumberStyles.Integer, CultureInfo.InvariantCulture, out v) && v >= 1 && v <= 65535) ports.Add(v);
        }
        return ports;
    }

    private static string MapStr(Dictionary<string, string> map, string key, string def)
    {
        string v;
        if (!map.TryGetValue(key, out v) || v == null || v.Length == 0) return def;
        return v;
    }

    private static int MapInt(Dictionary<string, string> map, string key, int def)
    {
        string v = MapStr(map, key, "");
        int n;
        if (v.Length > 0 && int.TryParse(v.Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out n)) return n;
        return def;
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

    private static byte[] BannerProbeForPort(int port)
    {
        if (port == 80 || port == 8000 || port == 8008 || port == 8080 || port == 8081 || port == 8888)
            return Latin1Bytes("HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: NetRecon/1.0\r\nConnection: close\r\n\r\n");
        if (port == 6379) return Latin1Bytes("PING\r\n");
        if (port == 11211) return Latin1Bytes("version\r\n");
        return new byte[0];
    }

    private static byte[] CaptureBannerRaw(string host, int port, int timeoutMs, int maxBytes, out int bytesRead, out long durationMs, out string errorCode, out string errorMessage)
    {
        Stopwatch sw = Stopwatch.StartNew();
        bytesRead = 0; durationMs = 0; errorCode = ""; errorMessage = "";
        MemoryStream ms = new MemoryStream();
        Socket sock = null;
        try
        {
            sock = ConnectTcp(host, port, timeoutMs);
            byte[] probe = BannerProbeForPort(port);
            if (probe.Length > 0) sock.Send(probe);
            long deadline = NowMs() + timeoutMs;
            bool timedOut = false;
            while (ms.Length < maxBytes)
            {
                int rem = (int)(deadline - NowMs());
                if (rem <= 0) { timedOut = true; break; }
                sock.ReceiveTimeout = Math.Min(rem, 60000);
                byte[] buf = new byte[Math.Min(4096, maxBytes - (int)ms.Length)];
                int r;
                try { r = sock.Receive(buf, 0, buf.Length, SocketFlags.None); }
                catch (SocketException se)
                {
                    if (se.SocketErrorCode == SocketError.TimedOut) { timedOut = true; break; }
                    break;
                }
                if (r <= 0) break;
                ms.Write(buf, 0, r);
                if (r < buf.Length) break;
            }
            bytesRead = (int)ms.Length;
            if (bytesRead == 0)
            {
                errorCode = timedOut ? "banner_timeout" : "banner_empty";
                errorMessage = timedOut ? "banner capture timed out" : "connection closed without banner data";
            }
        }
        catch (ReconErr err)
        {
            errorCode = "banner_connect_failed";
            errorMessage = err.Message;
        }
        catch (Exception ex)
        {
            errorCode = "banner_connect_failed";
            errorMessage = ex.Message;
        }
        finally
        {
            if (sock != null) try { sock.Close(); } catch (Exception) { }
            durationMs = sw.ElapsedMilliseconds;
        }
        return ms.ToArray();
    }

    private class FpInfo
    {
        public string Service = "unknown";
        public string Product = "";
        public string Version = "";
        public string Confidence = "low";
        public List<string> Evidence = new List<string>();
    }

    private static string FirstLine(string banner)
    {
        if (banner == null) return "";
        int idx = banner.IndexOf('\n');
        string line = idx >= 0 ? banner.Substring(0, idx) : banner;
        return line.TrimEnd('\r', '\n');
    }

    private static string HeaderValue(string banner, string header)
    {
        string[] lines = banner.Split('\n');
        foreach (string rawLine in lines)
        {
            string line = rawLine.TrimEnd('\r');
            if (line.StartsWith(header, StringComparison.OrdinalIgnoreCase))
                return line.Substring(header.Length).Trim();
        }
        return "";
    }

    private static FpInfo AnalyzeFingerprint(int port, byte[] raw, string banner)
    {
        FpInfo fp = new FpInfo();
        string first = FirstLine(banner);
        string head = banner.Length > 2048 ? banner.Substring(0, 2048) : banner;
        if (banner.StartsWith("SSH-"))
        {
            fp.Service = "ssh"; fp.Confidence = "high";
            string[] parts = first.Split('-');
            if (parts.Length >= 3)
            {
                fp.Product = parts[2];
                if (parts.Length >= 4) fp.Version = parts[3];
            }
            fp.Evidence.Add(first);
            return fp;
        }
        if (head.IndexOf("HTTP/", StringComparison.Ordinal) >= 0 || head.IndexOf("Server:", StringComparison.OrdinalIgnoreCase) >= 0)
        {
            fp.Service = port == 443 || port == 8443 ? "https" : "http"; fp.Confidence = "high";
            string server = HeaderValue(banner, "Server:");
            if (server.Length > 0) { fp.Product = server; fp.Evidence.Add("Server: " + server); }
            string title = "";
            int ti = head.IndexOf("<title>", StringComparison.OrdinalIgnoreCase);
            if (ti >= 0)
            {
                int te = head.IndexOf("</title>", ti + 7, StringComparison.OrdinalIgnoreCase);
                if (te > ti + 7) title = head.Substring(ti + 7, te - ti - 7).Trim();
            }
            if (title.Length > 0) fp.Evidence.Add("title: " + title);
            if (fp.Evidence.Count == 0) fp.Evidence.Add(first);
            return fp;
        }
        string[] ftpProducts = new string[] { "vsFTPd", "ProFTPD", "FileZilla", "Pure-FTPd", "Microsoft FTP" };
        foreach (string prod in ftpProducts)
        {
            if (head.IndexOf(prod, StringComparison.OrdinalIgnoreCase) >= 0)
            {
                fp.Service = "ftp"; fp.Product = prod; fp.Confidence = "high"; fp.Evidence.Add(first); return fp;
            }
        }
        if (head.StartsWith("220") && (head.IndexOf("ftp", StringComparison.OrdinalIgnoreCase) >= 0 || port == 21))
        {
            fp.Service = "ftp"; fp.Confidence = "medium"; fp.Evidence.Add(first); return fp;
        }
        string[] smtpProducts = new string[] { "Postfix", "Exim", "Sendmail", "Microsoft ESMTP", "Exchange" };
        foreach (string prod in smtpProducts)
        {
            if (head.IndexOf(prod, StringComparison.OrdinalIgnoreCase) >= 0)
            {
                fp.Service = "smtp"; fp.Product = prod; fp.Confidence = "high"; fp.Evidence.Add(first); return fp;
            }
        }
        if (head.StartsWith("220") && (head.IndexOf("smtp", StringComparison.OrdinalIgnoreCase) >= 0 || head.IndexOf("esmtp", StringComparison.OrdinalIgnoreCase) >= 0 || port == 25))
        {
            fp.Service = "smtp"; fp.Confidence = "medium"; fp.Evidence.Add(first); return fp;
        }
        if (head.StartsWith("+OK") && port == 110)
        {
            fp.Service = "pop3"; fp.Confidence = "medium"; fp.Evidence.Add(first); return fp;
        }
        if (head.StartsWith("* OK") && port == 143)
        {
            fp.Service = "imap"; fp.Confidence = "medium"; fp.Evidence.Add(first); return fp;
        }
        if (head.IndexOf("+PONG", StringComparison.OrdinalIgnoreCase) >= 0 || head.IndexOf("-NOAUTH", StringComparison.OrdinalIgnoreCase) >= 0 || (port == 6379 && head.IndexOf("Redis", StringComparison.OrdinalIgnoreCase) >= 0))
        {
            fp.Service = "redis"; fp.Product = "Redis"; fp.Confidence = "high"; fp.Evidence.Add(first); return fp;
        }
        if (head.StartsWith("VERSION "))
        {
            fp.Service = "memcached"; fp.Product = "Memcached"; fp.Version = first.Substring(8).Trim(); fp.Confidence = "high"; fp.Evidence.Add(first); return fp;
        }
        if (head.StartsWith("RFB "))
        {
            fp.Service = "vnc"; fp.Product = "VNC"; string[] parts = first.Split(' '); if (parts.Length >= 2) fp.Version = parts[1]; fp.Confidence = "high"; fp.Evidence.Add(first); return fp;
        }
        if (raw.Length >= 5 && raw[4] == 0x0a)
        {
            int end = 5;
            while (end < raw.Length && raw[end] != 0 && end < 128) end++;
            if (end > 5)
            {
                fp.Service = "mysql"; fp.Product = "MySQL"; fp.Version = Latin1String(raw, 5, end - 5); fp.Confidence = "high"; fp.Evidence.Add("mysql_handshake_version=" + fp.Version); return fp;
            }
        }
        if (raw.Length >= 4 && raw[0] == 0xfe && raw[1] == (byte)'S' && raw[2] == (byte)'M' && raw[3] == (byte)'B')
        {
            fp.Service = "smb"; fp.Product = "Microsoft SMB2"; fp.Confidence = "high"; fp.Evidence.Add("SMB2 negotiate response"); return fp;
        }
        if (raw.Length >= 4 && raw[0] == 0xff && raw[1] == (byte)'S' && raw[2] == (byte)'M' && raw[3] == (byte)'B')
        {
            fp.Service = "smb"; fp.Product = "Microsoft SMB1"; fp.Confidence = "high"; fp.Evidence.Add("SMB1 response"); return fp;
        }
        if (raw.Length >= 4 && raw[0] == 0x03 && raw[1] == 0x00 && raw[2] == 0x00)
        {
            fp.Service = "rdp"; fp.Product = "Microsoft RDP"; fp.Confidence = "medium"; fp.Evidence.Add("TPKT/X.224 header"); return fp;
        }
        if (raw.Length >= 2 && raw[0] == 0x16 && raw[1] == 0x03)
        {
            fp.Service = "tls"; fp.Product = "TLS"; fp.Confidence = "medium"; fp.Evidence.Add("TLS record header 16 03"); return fp;
        }
        fp.Service = ServiceForPort(port); fp.Confidence = "low";
        if (first.Length > 0) fp.Evidence.Add(first); else fp.Evidence.Add("open_port");
        return fp;
    }

    private static string FingerprintJson(int port, FpInfo fp)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"port\":").Append(port);
        sb.Append(",\"service\":"); Json.Str(sb, fp.Service);
        if (fp.Product.Length > 0) { sb.Append(",\"product\":"); Json.Str(sb, fp.Product); }
        if (fp.Version.Length > 0) { sb.Append(",\"version\":"); Json.Str(sb, fp.Version); }
        sb.Append(",\"confidence\":"); Json.Str(sb, fp.Confidence);
        sb.Append(",\"evidence\":[");
        for (int i = 0; i < fp.Evidence.Count; i++) { if (i > 0) sb.Append(','); Json.Str(sb, fp.Evidence[i]); }
        sb.Append("]}");
        return sb.ToString();
    }

    private static string BannerResultJson(int port, string banner, byte[] raw, int bytesRead, long durationMs, string errorCode, string errorMessage)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"port\":").Append(port);
        sb.Append(",\"banner\":"); Json.Str(sb, banner);
        if (raw.Length > 0) { sb.Append(",\"raw_hex\":"); Json.Str(sb, Hex(raw)); }
        sb.Append(",\"bytes_read\":").Append(bytesRead);
        sb.Append(",\"duration_ms\":").Append(durationMs);
        if (errorCode.Length > 0) { sb.Append(",\"error_code\":"); Json.Str(sb, errorCode); }
        if (errorMessage.Length > 0) { sb.Append(",\"error_message\":"); Json.Str(sb, errorMessage); }
        sb.Append("}");
        return sb.ToString();
    }

    private static string PortScanUdpJson(string host, int port, byte[] payload, UdpOutcome u, long durationMs, int maxBytes)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append("{\"host\":"); Json.Str(sb, host);
        sb.Append(",\"port\":").Append(port);
        sb.Append(",\"status\":"); Json.Str(sb, u.Status);
        sb.Append(",\"sent_hex\":"); Json.Str(sb, Hex(payload));
        sb.Append(",\"sent_bytes\":").Append(payload.Length);
        if (u.Status == "responded")
        {
            byte[] data = Slice(u.Data, 0, Math.Min(maxBytes, u.Data.Length));
            sb.Append(",\"response_hex\":"); Json.Str(sb, Hex(data));
            sb.Append(",\"response_base64\":"); Json.Str(sb, Convert.ToBase64String(data));
            sb.Append(",\"response_text\":"); Json.Str(sb, Encoding.UTF8.GetString(data));
            sb.Append(",\"response_bytes\":").Append(data.Length);
            if (u.Source.Length > 0) { sb.Append(",\"source\":"); Json.Str(sb, u.Source); }
        }
        else if (u.Status == "no_response")
        {
            sb.Append(",\"response_bytes\":0,\"error_code\":\"timeout\",\"error_message\":"); Json.Str(sb, "no UDP response received before timeout");
        }
        else
        {
            sb.Append(",\"response_bytes\":0,\"error_code\":"); Json.Str(sb, u.ErrorCode);
            sb.Append(",\"error_message\":"); Json.Str(sb, u.ErrorMessage);
        }
        sb.Append(",\"service\":"); Json.Str(sb, UdpService(port));
        sb.Append(",\"duration_ms\":").Append(durationMs).Append("}");
        return sb.ToString();
    }

    private static string PortScanEnhanceBridge(Dictionary<string, string> map)
    {
        string host = MapStr(map, "h", "").Trim();
        List<int> openPorts = ParseCsvPorts(MapStr(map, "op", ""));
        bool grabBanners = MapStr(map, "gb", "0") == "1";
        bool fingerprint = MapStr(map, "fp", "0") == "1";
        bool udpEnabled = MapStr(map, "ud", "0") == "1";
        int bannerTimeout = Math.Max(100, Math.Min(5000, MapInt(map, "bt", 1200)));
        int bannerMaxBytes = Math.Max(64, Math.Min(8192, MapInt(map, "bb", 2048)));
        List<int> udpPorts = ParseCsvPorts(MapStr(map, "up", ""));
        string udpHex = MapStr(map, "uh", "").Trim();
        int udpTimeout = Math.Max(100, Math.Min(10000, MapInt(map, "ut", 1500)));
        int udpMaxBytes = Math.Max(64, Math.Min(65536, MapInt(map, "um", 4096)));
        int budget = Math.Max(300, Math.Min(15000, MapInt(map, "eh", 6000)));
        long deadline = NowMs() + budget;
        byte[] udpPayload = new byte[0];
        if (udpEnabled && udpHex.Length > 0)
        {
            try { udpPayload = HexDecode(udpHex); }
            catch (Exception) { return "ok=0\nerror_code=invalid_udp_payload\nerror_message=udp payload hex is invalid"; }
        }
        StringBuilder bn = new StringBuilder();
        StringBuilder fps = new StringBuilder();
        StringBuilder ur = new StringBuilder();
        List<int> respondedUdp = new List<int>();
        List<int> banners = new List<int>();
        List<string> bannerJsons = new List<string>();
        Dictionary<int, byte[]> rawByPort = new Dictionary<int, byte[]>();
        Dictionary<int, string> textByPort = new Dictionary<int, string>();
        if (grabBanners || fingerprint)
        {
            List<int> sorted = new List<int>(openPorts);
            sorted.Sort();
            foreach (int port in sorted)
            {
                long rem = deadline - NowMs();
                if (rem < 20)
                {
                    if (grabBanners)
                    {
                        if (bn.Length > 0) bn.Append(',');
                        bn.Append(BannerResultJson(port, "", new byte[0], 0, 0, "budget_exhausted", "enhanced scan budget exhausted before banner capture"));
                    }
                    continue;
                }
                int timeout = (int)Math.Max(50, Math.Min(bannerTimeout, rem));
                int br; long dur; string ec; string em;
                byte[] raw;
                if (grabBanners)
                {
                    raw = CaptureBannerRaw(host, port, timeout, bannerMaxBytes, out br, out dur, out ec, out em);
                }
                else
                {
                    int dummyBr; long dummyDur; string dummyEc; string dummyEm;
                    raw = CaptureBannerRaw(host, port, timeout, bannerMaxBytes, out dummyBr, out dummyDur, out dummyEc, out dummyEm);
                    br = dummyBr; dur = dummyDur; ec = dummyEc; em = dummyEm;
                }
                rawByPort[port] = raw;
                string bannerText = Encoding.UTF8.GetString(raw);
                textByPort[port] = bannerText;
                if (grabBanners)
                {
                    if (banners.Count > 0) bn.Append(',');
                    bn.Append(BannerResultJson(port, bannerText, raw, br, dur, ec, em));
                    banners.Add(port);
                }
            }
        }
        if (fingerprint)
        {
            List<int> sortedFp = new List<int>(openPorts);
            sortedFp.Sort();
            foreach (int port in sortedFp)
            {
                byte[] raw = rawByPort.ContainsKey(port) ? rawByPort[port] : new byte[0];
                string bannerText = textByPort.ContainsKey(port) ? textByPort[port] : "";
                FpInfo info = AnalyzeFingerprint(port, raw, bannerText);
                if (fps.Length > 0) fps.Append(',');
                fps.Append(FingerprintJson(port, info));
            }
        }
        if (udpEnabled && udpPorts.Count > 0)
        {
            List<int> sortedU = new List<int>(udpPorts);
            sortedU.Sort();
            for (int ui = 0; ui < sortedU.Count; ui++)
            {
                int port = sortedU[ui];
                long rem = deadline - NowMs();
                if (rem < 20)
                {
                    UdpOutcome exhausted = new UdpOutcome();
                    exhausted.Status = "error"; exhausted.ErrorCode = "budget_exhausted"; exhausted.ErrorMessage = "enhanced scan budget exhausted before UDP probe";
                    if (ur.Length > 0) ur.Append(',');
                    ur.Append(PortScanUdpJson(host, port, udpPayload, exhausted, 0, udpMaxBytes));
                    continue;
                }
                int timeout = (int)Math.Max(50, Math.Min(udpTimeout, rem));
                Stopwatch usw = Stopwatch.StartNew();
                UdpOutcome u = UdpExchange(host, port, udpPayload, timeout, true);
                if (u.Status == "responded") respondedUdp.Add(port);
                if (ur.Length > 0) ur.Append(',');
                ur.Append(PortScanUdpJson(host, port, udpPayload, u, usw.ElapsedMilliseconds, udpMaxBytes));
            }
        }
        byte[] uPacked = new byte[respondedUdp.Count * 2];
        for (int ui = 0; ui < respondedUdp.Count; ui++)
        {
            uPacked[ui * 2] = (byte)((respondedUdp[ui] >> 8) & 0xff);
            uPacked[ui * 2 + 1] = (byte)(respondedUdp[ui] & 0xff);
        }
        StringBuilder outSb = new StringBuilder();
        outSb.Append("ok=1\n");
        outSb.Append("bn=[").Append(bn.ToString()).Append("]\n");
        outSb.Append("fp=[").Append(fps.ToString()).Append("]\n");
        outSb.Append("ur=[").Append(ur.ToString()).Append("]\n");
        outSb.Append("u=").Append(Hex(uPacked)).Append('\n');
        return outSb.ToString();
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        byte[] v;
        if (!args.TryGetValue(key, out v) || v == null || v.Length == 0) return def;
        string s = Encoding.UTF8.GetString(v);
        return s.Length > 0 ? s : def;
    }

    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def)
    {
        string s = ArgStr(args, key, "").Trim();
        if (s.Length == 0) return def;
        int v;
        if (int.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) return v;
        return def;
    }

    private static bool ArgBool(Dictionary<string, byte[]> args, string key, bool def)
    {
        string s = ArgStr(args, key, "").Trim().ToLowerInvariant();
        if (s.Length == 0) return def;
        if (s == "1" || s == "true" || s == "yes" || s == "on") return true;
        if (s == "0" || s == "false" || s == "no" || s == "off") return false;
        return def;
    }

    private static string Cap(string s, int maxChars)
    {
        if (s == null) return "";
        if (maxChars < 0) maxChars = 0;
        if (s.Length <= maxChars) return s;
        return s.Substring(0, maxChars);
    }

    private static void PutStr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, string val)
    {
        if (objOut != null) objOut[key] = val;
        else if (binOut != null) binOut[key] = Encoding.UTF8.GetBytes(val);
    }

    private static class Json
    {
        public static void Str(StringBuilder sb, string s)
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
                    else if (c < 0x20 || c > 0x7e) sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                    else sb.Append(c);
                }
            }
            sb.Append('"');
        }

        public static void StrLines(StringBuilder sb, string s)
        {
            sb.Append('[');
            if (!string.IsNullOrEmpty(s))
            {
                string[] parts = s.Split('\n');
                for (int i = 0; i < parts.Length; i++)
                {
                    if (parts[i].Length == 0) continue;
                    if (i > 0) sb.Append(',');
                    Str(sb, parts[i]);
                }
            }
            sb.Append(']');
        }
    }
}

public static class ReconBridge
{
    public static string Run(string action, string argsJson)
    {
        return NoOnePlugin.BridgeRun(action, argsJson);
    }
}
