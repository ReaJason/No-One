using System;
using System.Buffers.Binary;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.IO;
using System.Net.WebSockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;

public sealed class NoOneDotNetCoreStreamBridge
{
    private const int MinFrameSize = 72;
    private const int MaxWireFrame = 1048648;
    private object _connector;
    private readonly ConcurrentDictionary<string, Downlink> _downlinks = new ConcurrentDictionary<string, Downlink>();

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        if (!(value is object[] args) || args.Length == 0) return false;
        switch (args[0] as string)
        {
            case "init" when args.Length == 2:
                _connector = args[1] ?? throw new ArgumentNullException("connector");
                return true;
            case "is_stream" when args.Length == 2 && args[1] is HttpContext:
                return IsStream((HttpContext)args[1]);
            case "handle_async" when args.Length >= 4 && args[1] is HttpContext && args[3] is Task[]:
                return HandleAsync((HttpContext)args[1], args[2] as Func<Task>, (Task[])args[3]);
            case "handle" when args.Length >= 2 && args[1] is HttpContext:
                return HandleSync((HttpContext)args[1], args.Length > 2 ? args[2] as Func<Task> : null);
            case "handle_duplex" when args.Length == 6 && args[1] is byte[] && args[2] is HttpContext && args[3] is object[] && args[4] is byte[][] && args[5] is Task[]:
                return HandleDuplex((byte[])args[1], (HttpContext)args[2], (object[])args[3], (byte[][])args[4], (Task[])args[5]);
            case "shutdown":
                Shutdown();
                return true;
            default:
                return false;
        }
    }

    public override int GetHashCode() { return _downlinks.Count; }

    private static int Now() { return (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds(); }

    private static bool IsStream(HttpContext context)
    {
        string upgrade = context.Request.Headers["X-NNEP-Upgrade"].ToString();
        string contentType = (context.Request.ContentType ?? "").Split(';')[0].Trim().ToLowerInvariant();
        return upgrade.Length > 0 && (context.WebSockets.IsWebSocketRequest || contentType == "application/grpc+nnep" || contentType == "application/grpc-web+nnep");
    }

    private bool HandleAsync(HttpContext context, Func<Task> next, Task[] taskOut)
    {
        if (_connector == null || taskOut == null || taskOut.Length == 0) return false;
        string upgrade = context.Request.Headers["X-NNEP-Upgrade"].ToString();
        string contentType = (context.Request.ContentType ?? "").Split(';')[0].Trim().ToLowerInvariant();
        if (upgrade.Length > 0 && context.WebSockets.IsWebSocketRequest) { taskOut[0] = HandleWebSocketAsync(context, upgrade, next); return true; }
        if (upgrade.Length > 0 && (contentType == "application/grpc+nnep" || contentType == "application/grpc-web+nnep")) { taskOut[0] = HandleGRPCStreamAsync(context, upgrade, contentType == "application/grpc-web+nnep", next); return true; }
        return false;
    }

    private bool HandleSync(HttpContext context, Func<Task> next)
    {
        var taskOut = new Task[1];
        if (!HandleAsync(context, next, taskOut) || taskOut[0] == null) return false;
        taskOut[0].GetAwaiter().GetResult();
        return true;
    }

    private bool ValidateUpgrade(string value)
    {
        try
        {
            string base64 = value.Replace('-', '+').Replace('_', '/');
            if (base64.Length % 4 == 1) return false;
            int remainder = base64.Length % 4;
            if (remainder > 0) base64 = base64.PadRight(base64.Length + 4 - remainder, '=');
            byte[] wire = Convert.FromBase64String(base64);
            if (wire.Length < MinFrameSize || wire.Length > MaxWireFrame || (wire[2] & 15) != 1) return false;
            var holder = new byte[1][];
            return _connector.Equals(new object[] { wire, holder, Now() }) && holder[0] != null;
        }
        catch { return false; }
    }

    private bool FeedMux(string channel, byte[] wire) { return _connector.Equals(new object[] { "mux_feed", channel, wire, Now() }); }
    private string OpenMux(object sink)
    {
        var id = new object[1];
        return _connector.Equals(new object[] { "mux_open", "http_duplex", id, sink }) ? id[0] as string : null;
    }
    private void CloseMux(string channel) { if (channel != null) _connector.Equals(new object[] { "mux_close", channel }); }

    private static async Task<int> ReadPrefix(Stream input, byte[] buffer, CancellationToken cancellation)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int count = await input.ReadAsync(buffer.AsMemory(offset, buffer.Length - offset), cancellation);
            if (count == 0) return offset == 0 ? 0 : -1;
            offset += count;
        }
        return 1;
    }

    private static async Task<bool> ReadExact(Stream input, byte[] buffer, CancellationToken cancellation)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int count = await input.ReadAsync(buffer.AsMemory(offset, buffer.Length - offset), cancellation);
            if (count == 0) return false;
            offset += count;
        }
        return true;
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
            Status = status > 0 ? status : StatusCodes.Status200OK;
        }

        public static DuplexFormat FromArray(object[] raw)
        {
            if (raw == null) return new DuplexFormat(null, null, null, null, null, StatusCodes.Status200OK);
            return new DuplexFormat(
                raw.Length > 0 ? raw[0] as string : null,
                raw.Length > 1 ? raw[1] as string : null,
                raw.Length > 2 ? raw[2] as string : null,
                raw.Length > 3 ? raw[3] as string : null,
                raw.Length > 4 ? raw[4] as string[] : null,
                raw.Length > 5 && raw[5] is int ? (int)raw[5] : StatusCodes.Status200OK);
        }
    }

    private bool HandleDuplex(byte[] wire, HttpContext context, object[] format, byte[][] ack, Task[] taskOut)
    {
        if (_connector == null || ack.Length == 0 || taskOut.Length == 0) return false;
        object[] outer = UnpackDuplexOuter(wire);
        if (outer == null) return false;
        try
        {
            var decodeOut = new object[1];
            if (!_connector.Equals(new object[] { "_decode_ntlv", outer[0], decodeOut }) || !(decodeOut[0] is Dictionary<string, object>))
            {
                return RejectDuplex(context, ack, taskOut);
            }
            var request = (Dictionary<string, object>)decodeOut[0];
            string operation = MapString(request, "op");
            string channel = MapString(request, "channel");
            if (!ValidChannel(channel)) return RejectDuplex(context, ack, taskOut);
            if (operation == "duplex_down")
            {
                taskOut[0] = HandleDuplexDownlink(context, channel, DuplexFormat.FromArray(format));
                return true;
            }
            if (operation != "duplex_up") return RejectDuplex(context, ack, taskOut);
            byte[] packed = HandleDuplexUplink(request, (byte[])outer[1], channel);
            if (packed == null) return RejectDuplex(context, ack, taskOut);
            ack[0] = packed;
            taskOut[0] = Task.CompletedTask;
            return true;
        }
        catch { return RejectDuplex(context, ack, taskOut); }
    }

    private static bool RejectDuplex(HttpContext context, byte[][] ack, Task[] taskOut)
    {
        ack[0] = null;
        if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
        taskOut[0] = Task.CompletedTask;
        return true;
    }

    private object[] UnpackDuplexOuter(byte[] wire)
    {
        object[] sequence = { null, 0UL };
        object[] output = new object[7];
        if (!_connector.Equals(new object[] { "_unpack", wire, Now(), sequence, output }) || (int)output[1] != 0 || (uint)output[3] != 0 || ((int)output[2] & 0x41) != 0x40) return null;
        return new object[] { output[0], output[4] };
    }

    private static string MapString(Dictionary<string, object> map, string key)
    {
        object value;
        return map.TryGetValue(key, out value) ? value as string ?? "" : "";
    }

    private static bool ValidChannel(string channel)
    {
        if (channel.Length != 32) return false;
        foreach (char c in channel) if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
        return true;
    }

    private byte[] HandleDuplexUplink(Dictionary<string, object> request, byte[] trace, string channel)
    {
        if (!_downlinks.TryGetValue(channel, out Downlink downlink) || string.IsNullOrEmpty(downlink.MuxChannel)) return null;
        object value;
        if (!request.TryGetValue("frames", out value) || !(value is List<object>)) return null;
        foreach (object item in (List<object>)value)
        {
            if (!(item is byte[]) || !FeedMux(downlink.MuxChannel, (byte[])item)) { CloseMux(downlink.MuxChannel); return null; }
        }
        var encodeOut = new object[1];
        if (!_connector.Equals(new object[] { "_encode_ntlv", new Dictionary<string, object> { { "status", "ok" } }, encodeOut })) return null;
        byte[] nonce = new byte[12];
        if (!_connector.Equals(new object[] { "_random", nonce })) return null;
        int now = Now();
        nonce[0] = (byte)(now >> 24); nonce[1] = (byte)(now >> 16); nonce[2] = (byte)(now >> 8); nonce[3] = (byte)now;
        var packOut = new byte[1][];
        return _connector.Equals(new object[] { "_pack", 0, 0x41, 0U, trace, nonce, encodeOut[0], packOut }) ? packOut[0] : null;
    }

    private async Task HandleWebSocketAsync(HttpContext context, string auth, Func<Task> next)
    {
        if (!ValidateUpgrade(auth)) { if (next != null) await next(); return; }
        using var socket = await context.WebSockets.AcceptWebSocketAsync();
        using var sink = new WebSocketSink(socket);
        string channel = OpenMux(sink);
        if (channel == null) { socket.Abort(); return; }
        try
        {
            while (socket.State == WebSocketState.Open && !context.RequestAborted.IsCancellationRequested)
            {
                using var message = new MemoryStream();
                WebSocketReceiveResult part;
                do
                {
                    var buffer = new byte[Math.Min(65536, MaxWireFrame)];
                    part = await socket.ReceiveAsync(buffer, context.RequestAborted);
                    if (part.MessageType == WebSocketMessageType.Close) break;
                    if (part.MessageType != WebSocketMessageType.Binary || message.Length + part.Count > MaxWireFrame) { socket.Abort(); return; }
                    message.Write(buffer, 0, part.Count);
                } while (!part.EndOfMessage);
                if (part.MessageType == WebSocketMessageType.Close) break;
                if (!FeedMux(channel, message.ToArray())) break;
            }
            if (socket.State == WebSocketState.Open || socket.State == WebSocketState.CloseReceived) await socket.CloseOutputAsync(WebSocketCloseStatus.NormalClosure, "complete", context.RequestAborted);
            while (socket.State == WebSocketState.CloseSent && !context.RequestAborted.IsCancellationRequested)
            {
                var closeBuffer = new byte[1];
                var closeResult = await socket.ReceiveAsync(closeBuffer, context.RequestAborted);
                if (closeResult.MessageType == WebSocketMessageType.Close) break;
            }
        }
        finally { CloseMux(channel); }
    }

    private async Task HandleDuplexDownlink(HttpContext context, string channel, DuplexFormat format)
    {
        var sink = new DuplexEventSink(context.Response.Body, context.RequestAborted, format);
        var downlink = new Downlink(sink);
        if (!_downlinks.TryAdd(channel, downlink))
        {
            sink.Dispose();
            if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
            return;
        }
        string muxChannel = OpenMux(downlink);
        if (muxChannel == null)
        {
            _downlinks.TryRemove(channel, out _);
            sink.Dispose();
            if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
            return;
        }
        downlink.MuxChannel = muxChannel;
        try
        {
            context.Response.StatusCode = format.Status;
            context.Response.ContentType = "text/event-stream";
            context.Response.ContentLength = null;
            context.Response.Headers["Cache-Control"] = "no-store, no-transform";
            context.Response.Headers["X-Accel-Buffering"] = "no";
            if (format.Headers != null)
            {
                for (int i = 0; i + 1 < format.Headers.Length; i += 2)
                {
                    if (!ReservedStreamHeader(format.Headers[i])) context.Response.Headers[format.Headers[i]] = format.Headers[i + 1];
                }
            }
            await context.Response.StartAsync(context.RequestAborted);
            await context.Response.Body.FlushAsync(context.RequestAborted);
            await downlink.Completion.Task.WaitAsync(context.RequestAborted);
        }
        finally
        {
            _downlinks.TryRemove(channel, out _);
            CloseMux(muxChannel);
            sink.Dispose();
        }
    }

    private static bool ReservedStreamHeader(string name)
    {
        return name.Equals("Content-Type", StringComparison.OrdinalIgnoreCase)
            || name.Equals("Content-Length", StringComparison.OrdinalIgnoreCase)
            || name.Equals("Transfer-Encoding", StringComparison.OrdinalIgnoreCase)
            || name.Equals("Cache-Control", StringComparison.OrdinalIgnoreCase)
            || name.Equals("Connection", StringComparison.OrdinalIgnoreCase);
    }

    private static string EncodeEvent(byte[] wire, DuplexFormat format)
    {
        string carrier = format.Carrier;
        string encoding = format.Encoding;
        string encoded;
        if (carrier == "raw_body" && encoding == "raw" || carrier != "raw_body" && carrier != "template") encoded = Convert.ToBase64String(wire).Replace('+', '-').Replace('/', '_').TrimEnd('=');
        else if (encoding == "base64") encoded = Convert.ToBase64String(wire);
        else if (encoding == "hex")
        {
            var text = new StringBuilder(wire.Length * 2);
            foreach (byte b in wire) text.Append(b.ToString("x2"));
            encoded = text.ToString();
        }
        else encoded = Convert.ToBase64String(wire).Replace('+', '-').Replace('/', '_').TrimEnd('=');
        return carrier == "template" ? format.Prefix + encoded + format.Suffix : encoded;
    }

    private sealed class DuplexEventSink : IDisposable
    {
        private readonly Stream output;
        private readonly CancellationToken cancellation;
        private readonly DuplexFormat format;
        private readonly SemaphoreSlim writeLock = new SemaphoreSlim(1, 1);
        public TaskCompletionSource Completed;
        public DuplexEventSink(Stream output, CancellationToken cancellation, DuplexFormat format)
        {
            this.output = output;
            this.cancellation = cancellation;
            this.format = format;
        }
        public override bool Equals(object value)
        {
            if (!(value is object[] args) || args.Length == 0) return false;
            if (args[0] as string == "mux_eof") { if (Completed != null) Completed.TrySetResult(); return true; }
            if (args[0] as string != "mux_write" || args.Length < 2 || !(args[1] is byte[])) return false;
            return WriteEvent((byte[])args[1]).GetAwaiter().GetResult();
        }
        public override int GetHashCode() { return output.GetHashCode(); }
        private async Task<bool> WriteEvent(byte[] wire)
        {
            await writeLock.WaitAsync(cancellation);
            try
            {
                string payload = EncodeEvent(wire, format);
                byte[] record;
                if (payload.IndexOf('\n') < 0 && payload.IndexOf('\r') < 0)
                {
                    record = Encoding.UTF8.GetBytes("data: " + payload + "\n\n");
                }
                else
                {
                    string[] lines = payload.Replace("\r\n", "\n").Replace('\r', '\n').Split('\n');
                    var builder = new StringBuilder(payload.Length + lines.Length * 7 + 2);
                    foreach (string line in lines) builder.Append("data: ").Append(line).Append('\n');
                    builder.Append('\n');
                    record = Encoding.UTF8.GetBytes(builder.ToString());
                }
                await output.WriteAsync(record, cancellation);
                await output.FlushAsync(cancellation);
                return true;
            }
            catch { if (Completed != null) Completed.TrySetResult(); return false; }
            finally { writeLock.Release(); }
        }
        public void Dispose() { if (Completed != null) Completed.TrySetResult(); writeLock.Dispose(); }
    }

    private async Task HandleGRPCStreamAsync(HttpContext context, string auth, bool grpcWeb, Func<Task> next)
    {
        if (!ValidateUpgrade(auth)) { if (next != null) await next(); return; }
        if (!grpcWeb && !HttpProtocol.IsHttp2(context.Request.Protocol)) { context.Response.StatusCode = 505; return; }
        context.Response.StatusCode = StatusCodes.Status200OK;
        context.Response.ContentType = grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep";
        context.Response.Headers["Cache-Control"] = "no-store, no-transform";
        context.Response.Headers["X-Accel-Buffering"] = "no";
        await context.Response.StartAsync(context.RequestAborted);
        var sink = new StreamSink(context.Response.Body, context.RequestAborted, true);
        string channel = null;
        string grpcStatus = "0";
        try
        {
            channel = OpenMux(sink);
            await context.Response.Body.FlushAsync(context.RequestAborted);
            if (channel == null) { grpcStatus = "13"; return; }
            var header = new byte[5];
            while (true)
            {
                int prefixResult = await ReadPrefix(context.Request.Body, header, context.RequestAborted);
                if (prefixResult < 0) { grpcStatus = "3"; break; }
                if (prefixResult == 0) break;
                if (header[0] != 0) { grpcStatus = "3"; break; }
                int size = (header[1] << 24) | (header[2] << 16) | (header[3] << 8) | header[4];
                if (size < MinFrameSize || size > MaxWireFrame) { grpcStatus = "3"; break; }
                var wire = new byte[size];
                if (!await ReadExact(context.Request.Body, wire, context.RequestAborted)) { grpcStatus = "3"; break; }
                if (!FeedMux(channel, wire)) { grpcStatus = "13"; break; }
            }
        }
        finally
        {
            if (channel != null) CloseMux(channel);
            if (!context.RequestAborted.IsCancellationRequested)
            {
                if (grpcWeb)
                {
                    byte[] trailer = Encoding.ASCII.GetBytes("grpc-status: " + grpcStatus + "\r\n");
                    var prefix = new byte[5];
                    prefix[0] = 0x80;
                    BinaryPrimitives.WriteInt32BigEndian(prefix.AsSpan(1, 4), trailer.Length);
                    await context.Response.Body.WriteAsync(prefix, context.RequestAborted);
                    await context.Response.Body.WriteAsync(trailer, context.RequestAborted);
                    await context.Response.Body.FlushAsync(context.RequestAborted);
                }
                else context.Response.AppendTrailer("grpc-status", grpcStatus);
            }
            sink.Dispose();
        }
    }

    private void Shutdown()
    {
        foreach (string channel in _downlinks.Keys)
        {
            if (_downlinks.TryRemove(channel, out Downlink downlink))
            {
                downlink.Completion.TrySetResult();
                if (downlink.Sink is IDisposable) ((IDisposable)downlink.Sink).Dispose();
                CloseMux(downlink.MuxChannel);
            }
        }
        _connector = null;
    }

    private sealed class Downlink
    {
        public readonly object Sink;
        public readonly TaskCompletionSource Completion = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        public string MuxChannel;
        public Downlink(StreamSink sink) { Sink = sink; sink.Completed = Completion; }
        public Downlink(DuplexEventSink sink) { Sink = sink; sink.Completed = Completion; }
        public override bool Equals(object value) { return Sink.Equals(value); }
        public override int GetHashCode() { return Sink.GetHashCode(); }
    }

    private sealed class StreamSink : IDisposable
    {
        private readonly Stream output;
        private readonly CancellationToken cancellation;
        private readonly bool lengthPrefixedMessage;
        private readonly SemaphoreSlim writeLock = new SemaphoreSlim(1, 1);
        public TaskCompletionSource Completed;
        public StreamSink(Stream output, CancellationToken cancellation, bool lengthPrefixedMessage)
        {
            this.output = output;
            this.cancellation = cancellation;
            this.lengthPrefixedMessage = lengthPrefixedMessage;
        }
        public override bool Equals(object value)
        {
            if (!(value is object[] args) || args.Length < 1) return false;
            if (args[0] as string == "mux_eof") { if (Completed != null) Completed.TrySetResult(); return true; }
            if (args[0] as string != "mux_write" || args.Length < 2 || !(args[1] is byte[] wire)) return false;
            return WriteFrame(wire).GetAwaiter().GetResult();
        }
        public override int GetHashCode() { return output.GetHashCode(); }
        public async Task<bool> WriteFrame(byte[] wire)
        {
            await writeLock.WaitAsync(cancellation);
            try
            {
                var prefix = new byte[4];
                BinaryPrimitives.WriteInt32BigEndian(prefix, wire.Length);
                if (lengthPrefixedMessage) await output.WriteAsync(new byte[] { 0 }, cancellation);
                await output.WriteAsync(prefix, cancellation);
                await output.WriteAsync(wire, cancellation);
                await output.FlushAsync(cancellation);
                return true;
            }
            catch { if (Completed != null) Completed.TrySetResult(); return false; }
            finally { writeLock.Release(); }
        }
        public void Dispose() { if (Completed != null) Completed.TrySetResult(); writeLock.Dispose(); }
    }

    private sealed class WebSocketSink : IDisposable
    {
        private readonly WebSocket socket;
        private readonly SemaphoreSlim writeLock = new SemaphoreSlim(1, 1);
        public WebSocketSink(WebSocket socket) { this.socket = socket; }
        public override bool Equals(object value)
        {
            if (!(value is object[] args) || args.Length < 1) return false;
            if (args[0] as string == "mux_eof") return true;
            if (args[0] as string != "mux_write" || args.Length < 2 || !(args[1] is byte[] wire)) return false;
            writeLock.Wait();
            try { socket.SendAsync(wire, WebSocketMessageType.Binary, true, CancellationToken.None).GetAwaiter().GetResult(); return true; }
            catch { return false; }
            finally { writeLock.Release(); }
        }
        public override int GetHashCode() { return socket.GetHashCode(); }
        public void Dispose() { writeLock.Dispose(); }
    }
}
