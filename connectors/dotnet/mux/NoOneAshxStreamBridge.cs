using System;
using System.Collections.Generic;
using System.IO;
using System.Text;
using System.Reflection;
using System.Threading;

public sealed class NoOneAshxStreamBridge
{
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
        public string MuxChannel;
        public DuplexEndpoint(object connector, DuplexSink sink) { Connector = connector; Sink = sink; }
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

        public DuplexSink(HostAdapter host, DuplexFormat format) { this.host = host; this.format = format; }

        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length < 1 || !(args[0] is string)) return false;
            if ((string)args[0] == "mux_eof") { Close(); return true; }
            if ((string)args[0] != "mux_write" || args.Length < 2 || !(args[1] is byte[])) return false;
            return Write((byte[])args[1]);
        }

        public override int GetHashCode() { return host.GetHashCode(); }

        private static string EventPayload(byte[] wire, DuplexFormat format)
        {
            string carrier = format.Carrier;
            string encoding = format.Encoding;
            string encoded;
            if (carrier == "raw_body" && encoding == "raw" || carrier != "raw_body" && carrier != "template") encoded = Base64URL(wire);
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

        private static void WriteEvent(Stream target, byte[] wire, DuplexFormat format)
        {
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
                        if (format != null) WriteEvent(host.Output, wire, format);
                        host.Flush();
                    }
                    else if (format != null) WriteEvent(pending, wire, format);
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
                    // Mono needs a write to flush response headers before the long wait.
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

    private object _connector;
    private readonly Dictionary<string, DuplexEndpoint> _endpoints = new Dictionary<string, DuplexEndpoint>(StringComparer.Ordinal);
    private const int MinFrameSize = 72;
    private const int MaxWireFrame = 1048648;

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        string action = args[0] as string;
        if (action == "init" && args.Length == 2) { _connector = args[1]; return _connector != null; }
        if (action == "shutdown") { Shutdown(); _connector = null; return true; }
        if (action == "handle_duplex" && args.Length == 5) return HandleDuplex(args[1] as byte[], args[2] as HostAdapter, args[3] as object[], args[4] as byte[][]);
        return false;
    }

    public override int GetHashCode() { return _endpoints.Count; }

    private bool HandleDuplex(byte[] wire, HostAdapter host, object[] format, byte[][] ack)
    {
        return HandleDuplexFrame(wire, host, format, ack);
    }

    private bool HandleDuplexFrame(byte[] wire, HostAdapter host, object[] format, byte[][] ack)
    {
        if (_connector == null || wire == null || host == null || format == null || format.Length < 6 || ack == null || ack.Length == 0) return false;
        object[] sequence = new object[] { null, 0UL };
        object[] unpacked = new object[7];
        if (!_connector.Equals(new object[] { "_unpack", wire, Now(), sequence, unpacked }) || (int)unpacked[1] != 0 || (uint)unpacked[3] != 0 || ((int)unpacked[2] & 0x41) != 0x40) return false;
        try
        {
            object[] decoded = new object[1];
            if (!_connector.Equals(new object[] { "_decode_ntlv", unpacked[0], decoded })) return RejectDuplex(host, ack);
            Dictionary<string, object> request = decoded[0] as Dictionary<string, object>;
            if (request == null) return RejectDuplex(host, ack);
            string operation = MapString(request, "op"), channel = MapString(request, "channel");
            if (!ValidChannel(channel)) return RejectDuplex(host, ack);
            if (operation == "duplex_down") { HandleDuplexDownlink(host, channel, DuplexFormat.FromArray(format)); return true; }
            if (operation != "duplex_up") return RejectDuplex(host, ack);
            byte[] response = HandleDuplexUplink(request, (byte[])unpacked[4], channel);
            if (response == null) return RejectDuplex(host, ack);
            ack[0] = response;
            return true;
        }
        catch { return RejectDuplex(host, ack); }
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

    private static bool ValidChannel(string channel)
    {
        if (channel.Length != 32) return false;
        for (int i = 0; i < channel.Length; i++) if (!((channel[i] >= '0' && channel[i] <= '9') || (channel[i] >= 'a' && channel[i] <= 'f'))) return false;
        return true;
    }

    private void HandleDuplexDownlink(HostAdapter host, string channel, DuplexFormat format)
    {
        DuplexSink sink = new DuplexSink(host, format);
        DuplexEndpoint endpoint = new DuplexEndpoint(_connector, sink);
        lock (_endpoints)
        {
            if (_endpoints.ContainsKey(channel)) { host.Status(403); return; }
            _endpoints.Add(channel, endpoint);
        }
        object[] holder = new object[1];
        if (!_connector.Equals(new object[] { "mux_open", "http_duplex", holder, sink }) || !(holder[0] is string))
        {
            lock (_endpoints) _endpoints.Remove(channel);
            sink.Close();
            host.Status(403);
            return;
        }
        string muxChannel = (string)holder[0];
        endpoint.MuxChannel = muxChannel;
        try
        {
            host.Status(format.Status);
            host.HeaderValue("Content-Type", "text/event-stream");
            host.Buffered(false);
            host.HeaderValue("Cache-Control", "no-store, no-transform");
            host.HeaderValue("X-Accel-Buffering", "no");
            if (format.Headers != null) for (int i = 0; i + 1 < format.Headers.Length; i += 2) if (!ReservedStreamHeader(format.Headers[i])) host.HeaderValue(format.Headers[i], format.Headers[i + 1]);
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

    private static bool ReservedStreamHeader(string name)
    {
        return string.Equals(name, "Content-Type", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Content-Length", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Transfer-Encoding", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Cache-Control", StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, "Connection", StringComparison.OrdinalIgnoreCase);
    }

    private byte[] HandleDuplexUplink(Dictionary<string, object> request, byte[] trace, string channel)
    {
        DuplexEndpoint endpoint;
        lock (_endpoints) if (!_endpoints.TryGetValue(channel, out endpoint) || endpoint.MuxChannel == null) return null;
        object value;
        if (!request.TryGetValue("frames", out value) || !(value is List<object>)) return null;
        List<object> frames = (List<object>)value;
        for (int i = 0; i < frames.Count; i++)
        {
            byte[] frame = frames[i] as byte[];
            if (frame == null || !endpoint.Connector.Equals(new object[] { "mux_feed", endpoint.MuxChannel, frame, Now() }))
            {
                endpoint.Connector.Equals(new object[] { "mux_close", endpoint.MuxChannel });
                return null;
            }
        }
        object[] encoded = new object[1];
        if (!_connector.Equals(new object[] { "_encode_ntlv", new Dictionary<string, object> { { "status", "ok" } }, encoded })) return null;
        byte[] nonce = new byte[12];
        if (!_connector.Equals(new object[] { "_random", nonce })) return null;
        int now = Now();
        nonce[0] = (byte)(now >> 24); nonce[1] = (byte)(now >> 16); nonce[2] = (byte)(now >> 8); nonce[3] = (byte)now;
        byte[][] packed = new byte[1][];
        return _connector.Equals(new object[] { "_pack", 0, 0x41, 0U, trace, nonce, encoded[0], packed }) ? packed[0] : null;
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

    private static int Now() { return (int)(DateTime.UtcNow - new DateTime(1970, 1, 1)).TotalSeconds; }
}
