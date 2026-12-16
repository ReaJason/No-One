using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

public sealed class NoOnePlugin
{
    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        if (obj is not object[] ctx || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        if (ctx[1] is Dictionary<string, object> nestedArgs && ctx[2] is Dictionary<string, object> nestedOut)
        {
            RunScan(nestedArgs, nestedOut, false);
            return true;
        }
        if (ctx[1] is Dictionary<string, byte[]> legacyArgs && ctx[2] is Dictionary<string, byte[]> legacyOut)
        {
            RunScan(legacyArgs, legacyOut, true);
            return true;
        }
        return false;
    }

    public override int GetHashCode() => 0x5053434E;

    private static void RunScan(IDictionary args, IDictionary outMap, bool bin)
    {
        long t0 = Environment.TickCount64;
        string ip = ArgStr(args, "ip").Trim();
        if (ip.Length == 0)
        {
            SetErr(outMap, bin, "invalid_ip", "ip is required");
            return;
        }
        int[] ports = ParsePorts(args);
        if (ports == null || ports.Length == 0)
        {
            SetErr(outMap, bin, "invalid_ports", "ports list is required");
            return;
        }
        if (ports.Length > 1024)
        {
            SetErr(outMap, bin, "invalid_ports", "too many ports");
            return;
        }

        int timeoutMs = Math.Clamp(ArgInt(args, "t", 800), 100, 5000);
        int conc = Math.Min(ports.Length, Math.Clamp(ArgInt(args, "c", 64), 1, 128));
        int deadlineMs = Math.Clamp(ArgInt(args, "d", 15000), 500, 25000);

        if (!IPAddress.TryParse(ip, out IPAddress addr))
        {
            try
            {
                IPAddress[] resolved = Dns.GetHostAddresses(ip);
                if (resolved == null || resolved.Length == 0)
                {
                    SetErr(outMap, bin, "resolve_failed", "no addresses resolved");
                    return;
                }
                addr = resolved[0];
            }
            catch (Exception ex)
            {
                SetErr(outMap, bin, "resolve_failed", ex.Message);
                return;
            }
        }

        List<int> open = new List<int>();
        int checkedCount = 0;
        List<Task> inflight = new List<Task>(ports.Length);
        Action<Task, object> onDone = OnConnectDone;
        try
        {
            using SemaphoreSlim sem = new SemaphoreSlim(conc, conc);
            using CancellationTokenSource deadlineCts = new CancellationTokenSource(deadlineMs);
            CancellationToken deadlineToken = deadlineCts.Token;
            for (int i = 0; i < ports.Length; i++)
            {
                try { sem.Wait(deadlineToken); }
                catch (OperationCanceledException) { break; }

                Socket s = null;
                CancellationTokenSource cts = null;
                try
                {
                    s = new Socket(addr.AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                    cts = CancellationTokenSource.CreateLinkedTokenSource(deadlineToken);
                    cts.CancelAfter(timeoutMs);
                    checkedCount++;
                    Task connectTask = s.ConnectAsync(new IPEndPoint(addr, ports[i]), cts.Token).AsTask();
                    inflight.Add(connectTask.ContinueWith(
                        onDone,
                        new object[] { s, cts, sem, open, ports[i] },
                        TaskContinuationOptions.ExecuteSynchronously));
                }
                catch
                {
                    s?.Dispose();
                    cts?.Dispose();
                    sem.Release();
                }
            }
            if (inflight.Count > 0)
            {
                Task.WhenAll(inflight).GetAwaiter().GetResult();
            }
        }
        catch (Exception ex)
        {
            SetErr(outMap, bin, "scan_failed", ex.GetType().Name + ": " + ex.Message);
            return;
        }

        open.Sort();
        byte[] packed = new byte[open.Count * 2];
        for (int i = 0; i < open.Count; i++)
        {
            int p = open[i];
            packed[i * 2] = (byte)((p >> 8) & 0xff);
            packed[i * 2 + 1] = (byte)(p & 0xff);
        }

        PutStr(outMap, bin, "ok", "1");
        outMap["o"] = packed;
        PutStr(outMap, bin, "n", checkedCount.ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "ms", Math.Max(0, Environment.TickCount64 - t0).ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "b", "socket");
    }

    private static void OnConnectDone(Task t, object state)
    {
        object[] ctx = (object[])state;
        try
        {
            if (t.Status == TaskStatus.RanToCompletion)
            {
                List<int> open = (List<int>)ctx[3];
                lock (open) { open.Add((int)ctx[4]); }
            }
        }
        finally
        {
            try { ((Socket)ctx[0]).Dispose(); } catch { }
            try { ((CancellationTokenSource)ctx[1]).Dispose(); } catch { }
            ((SemaphoreSlim)ctx[2]).Release();
        }
    }

    private static int[] ParsePorts(IDictionary args)
    {
        if (args["p"] is byte[] raw && raw.Length >= 2 && (raw.Length & 1) == 0)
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
        string csv = ArgStr(args, "ports").Trim();
        if (csv.Length == 0) return null;
        string[] parts = csv.Split(" ,\t\r\n".ToCharArray(), StringSplitOptions.RemoveEmptyEntries);
        List<int> parsed = new List<int>(parts.Length);
        for (int i = 0; i < parts.Length; i++)
        {
            if (int.TryParse(parts[i], out int p) && p >= 1 && p <= 65535) parsed.Add(p);
        }
        return parsed.ToArray();
    }

    private static string ArgStr(IDictionary args, string key)
    {
        object v = args[key];
        if (v is byte[] b) return b.Length > 0 ? Encoding.UTF8.GetString(b) : "";
        return v != null ? Convert.ToString(v, CultureInfo.InvariantCulture) ?? "" : "";
    }

    private static int ArgInt(IDictionary args, string key, int def) =>
        int.TryParse(ArgStr(args, key).Trim(), out int n) ? n : def;

    private static void PutStr(IDictionary outMap, bool bin, string key, string val)
    {
        string s = val ?? "";
        outMap[key] = bin ? Encoding.UTF8.GetBytes(s) : s;
    }

    private static void SetErr(IDictionary outMap, bool bin, string code, string msg)
    {
        PutStr(outMap, bin, "ok", "0");
        PutStr(outMap, bin, "error_code", code);
        PutStr(outMap, bin, "error_message", msg ?? code);
    }
}
