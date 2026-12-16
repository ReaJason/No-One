using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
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
