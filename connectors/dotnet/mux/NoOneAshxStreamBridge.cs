using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;
using System.Threading;

public sealed class NoOneAshxStreamBridge
{
    private const int MinStatelessFrame = 64;
    private const int MinSessionFrame = 25;
    private const int MaxWireFrame = 1048640;
    private const int ReorderCap = 24;

    public sealed class HostAdapter
    {
        private readonly Stream output;
        private readonly Action<string, string> setHeader;
        private readonly Action<int> setStatus;
        private readonly Action<bool> setBuffered;
        private readonly Action flush;

        public HostAdapter(object context)
        {
            FieldInfo responseField = context.GetType().GetField("Response");
            object response = responseField != null ? responseField.GetValue(context) : context.GetType().GetProperty("Response").GetValue(context, null);
            Type type = response.GetType();
            FieldInfo outputField = type.GetField("OutputStream");
            this.output = (Stream)(outputField != null ? outputField.GetValue(response) : type.GetProperty("OutputStream").GetValue(response, null));
            MethodInfo append = type.GetMethod("AppendHeader");
            MethodInfo flushMethod = type.GetMethod("Flush");
            this.setHeader = delegate(string name, string value) { append.Invoke(response, new object[] { name, value }); };
            PropertyInfo statusProperty = type.GetProperty("StatusCode");
            FieldInfo statusField = type.GetField("StatusCode");
            this.setStatus = delegate(int value) { if (statusProperty != null) statusProperty.SetValue(response, value, null); else statusField.SetValue(response, value); };
            PropertyInfo bufferedProperty = type.GetProperty("BufferOutput");
            FieldInfo bufferedField = type.GetField("BufferOutput");
            this.setBuffered = delegate(bool value) { if (bufferedProperty != null) bufferedProperty.SetValue(response, value, null); else bufferedField.SetValue(response, value); };
            this.flush = delegate() { flushMethod.Invoke(response, new object[0]); };
        }

        public Stream Output { get { return output; } }
        public void HeaderValue(string name, string value) { setHeader(name, value); }
        public void Status(int value) { setStatus(value); }
        public void Buffered(bool value) { setBuffered(value); }
        public void Flush() { flush(); }
    }

    private sealed class DuplexEndpoint
    {
        public readonly object Connector;
        public readonly DuplexSink Sink;
        public readonly bool RawBinary;
        public string MuxChannel;
        public readonly object UplinkLock = new object();
        public ulong NextBatchSeq;
        public readonly Dictionary<ulong, byte[]> Reorder = new Dictionary<ulong, byte[]>();
        public DuplexEndpoint(object connector, DuplexSink sink, bool rawBinary) { Connector = connector; Sink = sink; RawBinary = rawBinary; }
    }

    private sealed class DuplexFormat
    {
        public readonly string Carrier;
        public readonly string Encoding;
        public readonly string Prefix;
        public readonly string Suffix;
        public readonly string[] Headers;
        public readonly int Status;

        private DuplexFormat(string carrier, string encoding, string prefix, string suffix, string[] headers, int status)
        {
            Carrier = carrier ?? "raw_body";
            Encoding = encoding ?? "raw";
            Prefix = prefix ?? "";
            Suffix = suffix ?? "";
            Headers = headers;
            Status = status > 0 ? status : 200;
        }

        public static DuplexFormat FromArray(object[] raw)
        {
            if (raw == null) return new DuplexFormat(null, null, null, null, null, 200);
            return new DuplexFormat(
                raw.Length > 0 ? raw[0] as string : null,
                raw.Length > 1 ? raw[1] as string : null,
                raw.Length > 2 ? raw[2] as string : null,
                raw.Length > 3 ? raw[3] as string : null,
                raw.Length > 4 ? raw[4] as string[] : null,
                raw.Length > 5 && raw[5] is int ? (int)raw[5] : 200);
        }
    }

    private sealed class DuplexSink
    {
        private readonly HostAdapter host;
        private readonly MemoryStream pending = new MemoryStream();
        private readonly object sync = new object();
        private bool started;
        private bool closed;
        private long lastActivity = DateTime.UtcNow.Ticks;
        private readonly DuplexFormat format;
        private readonly bool rawBinary;

        public DuplexSink(HostAdapter host, DuplexFormat format, bool rawBinary)
        {
            this.host = host;
            this.format = format;
            this.rawBinary = rawBinary;
        }

        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length < 1 || !(args[0] is string)) return false;
            string action = (string)args[0];
            if (action == "mux_eof") { Close(); return true; }
            if (action == "mux_is_writable") return !closed;
            if (action == "mux_on_writable") return false;
            if (action != "mux_write" || args.Length < 2 || !(args[1] is byte[])) return false;
            return Write((byte[])args[1]);
        }

        public override int GetHashCode() { return host.GetHashCode(); }

        private static string EventPayload(byte[] wire, DuplexFormat format)
        {
            string carrier = format.Carrier;
            string encoding = format.Encoding;
            string encoded;
            if ((carrier == "raw_body" && encoding == "raw") || (carrier != "raw_body" && carrier != "template")) encoded = Base64URL(wire);
            else if (encoding == "base64") encoded = Convert.ToBase64String(wire);
            else if (encoding == "hex")
            {
                StringBuilder text = new StringBuilder(wire.Length * 2);
                for (int i = 0; i < wire.Length; i++) text.Append(wire[i].ToString("x2"));
                encoded = text.ToString();
            }
            else encoded = Base64URL(wire);
            return carrier == "template" ? format.Prefix + encoded + format.Suffix : encoded;
        }

        private static string Base64URL(byte[] wire) { return Convert.ToBase64String(wire).Replace('+', '-').Replace('/', '_').TrimEnd('='); }

        private void WriteRecord(Stream target, byte[] wire)
        {
            if (rawBinary)
            {
                target.Write(wire, 0, wire.Length);
                return;
            }
            string payload = EventPayload(wire, format);
            byte[] record;
            if (payload.IndexOf('\n') < 0 && payload.IndexOf('\r') < 0)
            {
                record = Encoding.UTF8.GetBytes("data: " + payload + "\n\n");
            }
            else
            {
                string[] lines = payload.Replace("\r\n", "\n").Replace('\r', '\n').Split('\n');
                StringBuilder builder = new StringBuilder(payload.Length + lines.Length * 7 + 2);
                for (int i = 0; i < lines.Length; i++) builder.Append("data: ").Append(lines[i]).Append('\n');
                builder.Append('\n');
                record = Encoding.UTF8.GetBytes(builder.ToString());
            }
            target.Write(record, 0, record.Length);
        }

        public bool Write(byte[] wire)
        {
            lock (sync)
            {
                if (closed) return false;
                try
                {
                    if (started)
                    {
                        WriteRecord(host.Output, wire);
                        host.Flush();
                    }
                    else
                    {
                        WriteRecord(pending, wire);
                    }
                    lastActivity = DateTime.UtcNow.Ticks;
                    Monitor.PulseAll(sync);
                    return true;
                }
                catch
                {
                    closed = true;
                    Monitor.PulseAll(sync);
                    return false;
                }
            }
        }

        public void Start()
        {
            lock (sync)
            {
                if (started || closed) return;
                if (pending.Length > 0)
                {
                    byte[] initial = pending.ToArray();
                    host.Output.Write(initial, 0, initial.Length);
                }
                else
                {
                    host.Output.Write(new byte[1], 0, 0);
                }
                host.Flush();
                pending.SetLength(0);
                started = true;
                lastActivity = DateTime.UtcNow.Ticks;
            }
        }

        public bool AwaitActivity(int idleMilliseconds)
        {
            lock (sync)
            {
                if (closed) return false;
                long elapsed = (DateTime.UtcNow.Ticks - lastActivity) / TimeSpan.TicksPerMillisecond;
                int remaining = (int)Math.Max(0, idleMilliseconds - elapsed);
                if (remaining <= 0) return false;
                Monitor.Wait(sync, remaining);
                elapsed = (DateTime.UtcNow.Ticks - lastActivity) / TimeSpan.TicksPerMillisecond;
                return !closed && elapsed < idleMilliseconds;
            }
        }

        public void Close()
        {
            lock (sync) { closed = true; Monitor.PulseAll(sync); }
        }
    }

    private sealed class ReflectedWebSocketSink
    {
        private readonly object ws;
        private readonly MethodInfo sendAsync;
        private readonly object binaryType;
        private readonly object cancelNone;
        private readonly MethodInfo taskWait;
        private readonly object writeLock = new object();
        private volatile bool closed;

        public ReflectedWebSocketSink(object ws, MethodInfo sendAsync, object binaryType, object cancelNone, MethodInfo taskWait)
        {
            this.ws = ws;
            this.sendAsync = sendAsync;
            this.binaryType = binaryType;
            this.cancelNone = cancelNone;
            this.taskWait = taskWait;
        }

        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length == 0 || !(args[0] is string)) return false;
            string action = (string)args[0];
            if (action == "mux_eof") { closed = true; return true; }
            if (action == "mux_is_writable") return !closed;
            if (action == "mux_on_writable") return false;
            if (action != "mux_write" || args.Length < 2 || !(args[1] is byte[])) return false;
            byte[] wire = (byte[])args[1];
            lock (writeLock)
            {
                if (closed) return false;
                try
                {
                    object task = sendAsync.Invoke(ws, new object[] { new ArraySegment<byte>(wire), binaryType, true, cancelNone });
                    taskWait.Invoke(task, null);
                    return true;
                }
                catch { closed = true; return false; }
            }
        }

        public override int GetHashCode() { return ws.GetHashCode(); }
    }

    private object _connector;
    private byte[] _magic;
    private readonly Dictionary<string, DuplexEndpoint> _endpoints = new Dictionary<string, DuplexEndpoint>(StringComparer.Ordinal);

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        string action = args[0] as string;
        if (action == "init" && args.Length == 2)
        {
            _connector = args[1];
            if (_connector == null) return false;
            byte[][] magicOut = new byte[1][];
            if (!_connector.Equals(new object[] { "_magic", magicOut }) || magicOut[0] == null || magicOut[0].Length != 2) return false;
            _magic = magicOut[0];
            return true;
        }
        if (action == "shutdown") { Shutdown(); _connector = null; return true; }
        if (action == "handle_duplex" && args.Length == 5) return HandleDuplex(args[1] as byte[], args[2] as HostAdapter, args[3] as object[], args[4] as byte[][]);
        if (action == "handle_ws" && args.Length == 3 && args[2] is object[]) return HandleNet45WebSocket(args[1], (object[])args[2]);
        return false;
    }

    public override int GetHashCode() { return _endpoints.Count; }

    private bool HandleDuplex(byte[] wire, HostAdapter host, object[] format, byte[][] ack)
    {
        if (_connector == null || _magic == null || wire == null || host == null || format == null || format.Length < 6 || ack == null || ack.Length == 0) return false;
        // Fast-path binary uplink: Magic[0..2] || 0x3F || 0x40 || Random(12B) + 8B BatchSeq + concatenated 25B frames
        if (wire.Length >= 24 && wire[0] == _magic[0] && wire[1] == _magic[1] && wire[2] == 0x3F && wire[3] == 0x40)
        {
            return HandleBinaryUplink(wire, host, ack);
        }
        if (wire.Length < MinStatelessFrame) return false;
        object[] unpacked = new object[6];
        if (!_connector.Equals(new object[] { "_unpack_stateless", wire, Now(), unpacked })) return false;
        int mode = (int)unpacked[1];
        int flags = (int)unpacked[2];
        int reqSuite = (int)unpacked[3];
        byte[] trace = (byte[])unpacked[4];
        if (mode != 0 || (flags & 0x41) != 0x40) return false;
        try
        {
            object[] decoded = new object[1];
            if (!_connector.Equals(new object[] { "_decode_ntlv", unpacked[0], decoded })) return RejectDuplex(host, ack);
            Dictionary<string, object> request = decoded[0] as Dictionary<string, object>;
            if (request == null) return RejectDuplex(host, ack);
            string operation = MapString(request, "op");
            string channel = MapString(request, "channel");
            if (operation != "duplex_open" || !ValidChannel(channel)) return RejectDuplex(host, ack);
            object suitesObj;
            request.TryGetValue("suites", out suitesObj);
            byte[] clientSalt = MapBytes(request, "client_salt");
            bool reqRawBinary = MapBool(request, "raw_binary", false);
            DuplexFormat fmt = DuplexFormat.FromArray(format);
            bool rawBinary = reqRawBinary && fmt.Carrier == "raw_body" && fmt.Encoding == "raw";
            HandleDuplexDownlink(host, channel, fmt, rawBinary, suitesObj, clientSalt, reqSuite, trace, request);
            ack[0] = null;
            return true;
        }
        catch { return RejectDuplex(host, ack); }
    }

    private bool HandleBinaryUplink(byte[] wire, HostAdapter host, byte[][] ack)
    {
        ack[0] = null;
        string channel = Hex(wire, 0, 16);
        ulong batchSeq = ReadBE64(wire, 16);
        DuplexEndpoint endpoint;
        lock (_endpoints)
        {
            if (!_endpoints.TryGetValue(channel, out endpoint) || endpoint.MuxChannel == null)
            {
                host.Status(403);
                return true;
            }
        }
        int okStatus = endpoint.RawBinary ? 204 : 200;
        if (batchSeq == ulong.MaxValue)
        {
            lock (_endpoints) _endpoints.Remove(channel);
            endpoint.Connector.Equals(new object[] { "mux_close", endpoint.MuxChannel });
            endpoint.Sink.Close();
            host.Status(okStatus);
            return true;
        }
        int off = 24;
        while (off < wire.Length)
        {
            if (off + 9 > wire.Length) { host.Status(403); return true; }
            uint payloadLen = ReadBE32(wire, off + 5);
            if (payloadLen > 1048576 || off + MinSessionFrame + (long)payloadLen > wire.Length) { host.Status(403); return true; }
            off += MinSessionFrame + (int)payloadLen;
        }
        byte[] batchBytes = new byte[wire.Length - 24];
        Buffer.BlockCopy(wire, 24, batchBytes, 0, batchBytes.Length);

        List<byte[]> ready = new List<byte[]>();
        lock (endpoint.UplinkLock)
        {
            if (batchSeq >= endpoint.NextBatchSeq + ReorderCap)
            {
                host.Status(403);
                return true;
            }
            if (batchSeq < endpoint.NextBatchSeq || endpoint.Reorder.ContainsKey(batchSeq))
            {
                host.Status(okStatus);
                return true;
            }
            if (batchSeq == endpoint.NextBatchSeq)
            {
                ready.Add(batchBytes);
                endpoint.NextBatchSeq++;
                byte[] buffered;
                while (endpoint.Reorder.TryGetValue(endpoint.NextBatchSeq, out buffered))
                {
                    endpoint.Reorder.Remove(endpoint.NextBatchSeq);
                    ready.Add(buffered);
                    endpoint.NextBatchSeq++;
                }
            }
            else
            {
                if (endpoint.Reorder.Count >= ReorderCap)
                {
                    host.Status(403);
                    return true;
                }
                endpoint.Reorder[batchSeq] = batchBytes;
                host.Status(okStatus);
                return true;
            }
            for (int b = 0; b < ready.Count; b++)
            {
                if (ready[b].Length > 0 && !endpoint.Connector.Equals(new object[] { "mux_feed", endpoint.MuxChannel, ready[b], Now() }))
                {
                    endpoint.Connector.Equals(new object[] { "mux_close", endpoint.MuxChannel });
                    endpoint.Sink.Close();
                    host.Status(403);
                    return true;
                }
            }
        }
        host.Status(okStatus);
        return true;
    }

    private void HandleDuplexDownlink(HostAdapter host, string channel, DuplexFormat format, bool rawBinary, object suitesObj, byte[] clientSalt, int reqSuite, byte[] trace, Dictionary<string, object> requestMap)
    {
        DuplexSink sink = new DuplexSink(host, format, rawBinary);
        DuplexEndpoint endpoint = new DuplexEndpoint(_connector, sink, rawBinary && format.Status == 200);
        lock (_endpoints)
        {
            if (_endpoints.ContainsKey(channel)) { host.Status(403); return; }
            _endpoints.Add(channel, endpoint);
        }
        object[] idOut = new object[1];
        byte[][] respOut = new byte[1][];
        if (!_connector.Equals(new object[] { "mux_open_duplex", "http_duplex", idOut, sink, suitesObj, clientSalt, reqSuite, trace, respOut, requestMap })
            || !(idOut[0] is string) || respOut[0] == null)
        {
            lock (_endpoints) _endpoints.Remove(channel);
            sink.Close();
            host.Status(403);
            return;
        }
        string muxChannel = (string)idOut[0];
        endpoint.MuxChannel = muxChannel;
        try
        {
            host.Status(format.Status);
            host.HeaderValue("Content-Type", rawBinary ? "application/octet-stream" : "text/event-stream");
            host.Buffered(false);
            host.HeaderValue("Cache-Control", "no-store, no-transform");
            host.HeaderValue("X-Accel-Buffering", "no");
            if (format.Headers != null)
            {
                for (int i = 0; i + 1 < format.Headers.Length; i += 2)
                    if (!ReservedStreamHeader(format.Headers[i])) host.HeaderValue(format.Headers[i], format.Headers[i + 1]);
            }
            sink.Write(respOut[0]);
            sink.Start();
            while (sink.AwaitActivity(60000)) { }
        }
        finally
        {
            lock (_endpoints) _endpoints.Remove(channel);
            endpoint.Connector.Equals(new object[] { "mux_close", muxChannel });
            sink.Close();
        }
    }

    // IIS 8+ (.NET 4.5+) native WebSocket handler invoked via AspNetWebSocketContext reflection
    private bool HandleNet45WebSocket(object wsContext, object[] taskOut)
    {
        if (_connector == null || wsContext == null || taskOut == null || taskOut.Length == 0) return false;
        try
        {
            PropertyInfo headersProp = wsContext.GetType().GetProperty("Headers");
            if (headersProp != null)
            {
                object headers = headersProp.GetValue(wsContext, null);
                if (headers != null)
                {
                    PropertyInfo indexer = headers.GetType().GetProperty("Item", new Type[] { typeof(string) });
                    if (indexer != null)
                    {
                        string upgrade = indexer.GetValue(headers, new object[] { "X-NNEP-Upgrade" }) as string;
                        if (!string.IsNullOrEmpty(upgrade) && !ValidateUpgradeHeader(upgrade)) return false;
                    }
                }
            }
            PropertyInfo wsProp = wsContext.GetType().GetProperty("WebSocket");
            if (wsProp == null) return false;
            object ws = wsProp.GetValue(wsContext, null);
            if (ws == null) return false;

            Type wsType = ws.GetType();
            MethodInfo receiveAsync = null;
            MethodInfo sendAsync = null;
            MethodInfo closeOutputAsync = null;
            MethodInfo[] methods = wsType.GetMethods(BindingFlags.Public | BindingFlags.Instance);
            for (int i = 0; i < methods.Length; i++)
            {
                MethodInfo m = methods[i];
                ParameterInfo[] ps = m.GetParameters();
                if (m.Name == "ReceiveAsync" && ps.Length == 2 && ps[0].ParameterType == typeof(ArraySegment<byte>)) receiveAsync = m;
                else if (m.Name == "SendAsync" && ps.Length == 4 && ps[0].ParameterType == typeof(ArraySegment<byte>)) sendAsync = m;
                else if (m.Name == "CloseOutputAsync" && ps.Length == 3 && ps[1].ParameterType == typeof(string)) closeOutputAsync = m;
            }
            if (receiveAsync == null || sendAsync == null) return false;
            Type ctType = receiveAsync.GetParameters()[1].ParameterType;
            Type msgTypeEnum = sendAsync.GetParameters()[1].ParameterType;
            Type closeStatusEnum = closeOutputAsync != null ? closeOutputAsync.GetParameters()[0].ParameterType : null;
            Type taskType = sendAsync.ReturnType;
            if (ctType == null || msgTypeEnum == null || taskType == null) return false;

            object cancelNone = Activator.CreateInstance(ctType);
            object binaryType = Enum.Parse(msgTypeEnum, "Binary");
            object closeType = Enum.Parse(msgTypeEnum, "Close");
            object normalClosure = closeStatusEnum != null ? Enum.Parse(closeStatusEnum, "NormalClosure") : null;

            PropertyInfo stateProp = wsType.GetProperty("State");
            MethodInfo taskWait = taskType.GetMethod("Wait", Type.EmptyTypes);
            object factory = taskType.GetProperty("Factory").GetValue(null, null);
            MethodInfo startNew = factory.GetType().GetMethod("StartNew", new Type[] { typeof(Action) });
            if (stateProp == null || taskWait == null || startNew == null) return false;

            Action pump = delegate()
            {
                ReflectedWebSocketSink sink = new ReflectedWebSocketSink(ws, sendAsync, binaryType, cancelNone, taskWait);
                object[] idOut = new object[1];
                if (!_connector.Equals(new object[] { "mux_open", "websocket", idOut, sink }) || !(idOut[0] is string)) return;
                string channel = (string)idOut[0];
                try
                {
                    byte[] buffer = new byte[65536];
                    while (stateProp.GetValue(ws, null).ToString() == "Open")
                    {
                        using (MemoryStream msg = new MemoryStream())
                        {
                            bool end = false;
                            bool isClose = false;
                            while (!end)
                            {
                                object recvTask = receiveAsync.Invoke(ws, new object[] { new ArraySegment<byte>(buffer), cancelNone });
                                taskWait.Invoke(recvTask, null);
                                object result = recvTask.GetType().GetProperty("Result").GetValue(recvTask, null);
                                object mt = result.GetType().GetProperty("MessageType").GetValue(result, null);
                                if (mt.Equals(closeType)) { isClose = true; break; }
                                if (!mt.Equals(binaryType)) return;
                                int count = (int)result.GetType().GetProperty("Count").GetValue(result, null);
                                if (msg.Length + count > MaxWireFrame) return;
                                if (count > 0) msg.Write(buffer, 0, count);
                                end = (bool)result.GetType().GetProperty("EndOfMessage").GetValue(result, null);
                            }
                            if (isClose) break;
                            if (!_connector.Equals(new object[] { "mux_feed", channel, msg.ToArray(), Now() })) break;
                        }
                    }
                    string st = stateProp.GetValue(ws, null).ToString();
                    if ((st == "Open" || st == "CloseReceived") && closeOutputAsync != null)
                    {
                        object ct = closeOutputAsync.Invoke(ws, new object[] { normalClosure, "complete", cancelNone });
                        taskWait.Invoke(ct, null);
                    }
                }
                catch { }
                finally
                {
                    _connector.Equals(new object[] { "mux_close", channel });
                }
            };
            taskOut[0] = startNew.Invoke(factory, new object[] { pump });
            return taskOut[0] != null;
        }
        catch { return false; }
    }

    private bool ValidateUpgradeHeader(string value)
    {
        try
        {
            string b64 = value.Replace('-', '+').Replace('_', '/');
            int rem = b64.Length % 4;
            if (rem == 1) return false;
            if (rem > 0) b64 = b64.PadRight(b64.Length + 4 - rem, '=');
            byte[] wire = Convert.FromBase64String(b64);
            if (wire.Length < MinStatelessFrame || wire.Length > MaxWireFrame) return false;
            object[] unpacked = new object[6];
            return _connector.Equals(new object[] { "_unpack_stateless", wire, Now(), unpacked }) && (int)unpacked[1] == 1;
        }
        catch { return false; }
    }

    private static bool RejectDuplex(HostAdapter host, byte[][] ack)
    {
        ack[0] = null;
        host.Status(403);
        return true;
    }

    private static string MapString(Dictionary<string, object> map, string key)
    {
        object value;
        return map.TryGetValue(key, out value) ? value as string ?? "" : "";
    }

    private static byte[] MapBytes(Dictionary<string, object> map, string key)
    {
        object value;
        if (!map.TryGetValue(key, out value) || value == null) return null;
        if (value is byte[]) return (byte[])value;
        if (value is string) return Encoding.UTF8.GetBytes((string)value);
        return null;
    }

    private static bool MapBool(Dictionary<string, object> map, string key, bool fallback)
    {
        object value;
        if (!map.TryGetValue(key, out value) || value == null) return fallback;
        if (value is bool) return (bool)value;
        string s = value as string;
        return s == "true" || s == "1";
    }

    private static bool ValidChannel(string channel)
    {
        if (channel.Length != 32) return false;
        for (int i = 0; i < channel.Length; i++) if (!((channel[i] >= '0' && channel[i] <= '9') || (channel[i] >= 'a' && channel[i] <= 'f'))) return false;
        return true;
    }

    private static bool ReservedStreamHeader(string name)
    {
        return string.Equals(name, "Content-Type", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Content-Length", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Transfer-Encoding", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Cache-Control", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Connection", StringComparison.OrdinalIgnoreCase);
    }

    private void Shutdown()
    {
        string[] channels;
        lock (_endpoints) channels = new List<string>(_endpoints.Keys).ToArray();
        for (int i = 0; i < channels.Length; i++)
        {
            DuplexEndpoint endpoint;
            lock (_endpoints) { if (!_endpoints.TryGetValue(channels[i], out endpoint)) continue; _endpoints.Remove(channels[i]); }
            endpoint.Sink.Close();
            if (_connector != null && endpoint.MuxChannel != null) _connector.Equals(new object[] { "mux_close", endpoint.MuxChannel });
        }
    }

    private static string Hex(byte[] b, int off, int len)
    {
        StringBuilder sb = new StringBuilder(len * 2);
        for (int i = 0; i < len; i++) sb.Append(b[off + i].ToString("x2"));
        return sb.ToString();
    }

    private static uint ReadBE32(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }
    private static ulong ReadBE64(byte[] b, int o) { return ((ulong)ReadBE32(b, o) << 32) | ReadBE32(b, o + 4); }
    private static int Now() { return (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds; }
}
