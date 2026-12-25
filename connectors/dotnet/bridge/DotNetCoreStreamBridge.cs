using System;
using System.Buffers;
using System.Buffers.Binary;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.IO;
using System.Net.WebSockets;
using System.Text;
using System.Threading;
using System.Threading.Channels;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;

public sealed class NoOneDotNetCoreStreamBridge
{
    private const int MinStatelessFrame = 64;
    private const int MinSessionFrame = 25;
    private const int MaxWireFrame = 1048640;
    private const int ReorderCap = 24;
    private const long HighWaterBytes = 4 * 1024 * 1024;
    private const long LowWaterBytes = 2 * 1024 * 1024;

    private object _connector;
    private byte[] _magic;
    private readonly ConcurrentDictionary<string, Downlink> _downlinks = new ConcurrentDictionary<string, Downlink>(StringComparer.Ordinal);

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        if (!(value is object[] args) || args.Length == 0) return false;
        switch (args[0] as string)
        {
            case "init" when args.Length == 2:
                _connector = args[1] ?? throw new ArgumentNullException("connector");
                var magicOut = new byte[1][];
                if (!_connector.Equals(new object[] { "_magic", magicOut }) || magicOut[0] == null || magicOut[0].Length != 2) return false;
                _magic = magicOut[0];
                return true;
            case "is_stream" when args.Length == 2 && args[1] is HttpContext:
                return IsStream((HttpContext)args[1]);
            case "handle_async" when args.Length >= 4 && args[1] is HttpContext && args[3] is Task[]:
                return HandleAsync((HttpContext)args[1], args[2] as Func<Task>, (Task[])args[3]);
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

    private static bool IsGrpcContentType(string contentType)
    {
        return contentType == "application/grpc+nnep" || contentType == "application/grpc" || contentType == "application/grpc-web+nnep";
    }

    private static bool IsStream(HttpContext context)
    {
        string upgrade = context.Request.Headers["X-NNEP-Upgrade"].ToString();
        string contentType = (context.Request.ContentType ?? "").Split(';')[0].Trim().ToLowerInvariant();
        return upgrade.Length > 0 && (context.WebSockets.IsWebSocketRequest || IsGrpcContentType(contentType));
    }

    private bool HandleAsync(HttpContext context, Func<Task> next, Task[] taskOut)
    {
        if (_connector == null || taskOut == null || taskOut.Length == 0) return false;
        string upgrade = context.Request.Headers["X-NNEP-Upgrade"].ToString();
        string contentType = (context.Request.ContentType ?? "").Split(';')[0].Trim().ToLowerInvariant();
        if (upgrade.Length > 0 && context.WebSockets.IsWebSocketRequest) { taskOut[0] = HandleWebSocketAsync(context, upgrade, next); return true; }
        if (upgrade.Length > 0 && IsGrpcContentType(contentType))
        {
            taskOut[0] = HandleGRPCStreamAsync(context, upgrade, contentType, contentType == "application/grpc-web+nnep", next);
            return true;
        }
        return false;
    }

    private bool ValidateUpgrade(string value)
    {
        try
        {
            string base64 = value.Replace('-', '+').Replace('_', '/');
            int remainder = base64.Length % 4;
            if (remainder == 1) return false;
            if (remainder > 0) base64 = base64.PadRight(base64.Length + 4 - remainder, '=');
            byte[] wire = Convert.FromBase64String(base64);
            if (wire.Length < MinStatelessFrame || wire.Length > MaxWireFrame) return false;
            var unpacked = new object[6];
            return _connector.Equals(new object[] { "_unpack_stateless", wire, Now(), unpacked }) && (int)unpacked[1] == 1;
        }
        catch { return false; }
    }

    private bool FeedMux(string channel, byte[] wire) { return _connector.Equals(new object[] { "mux_feed", channel, wire, Now() }); }
    private string OpenMux(string transport, object sink)
    {
        var id = new object[1];
        return _connector.Equals(new object[] { "mux_open", transport, id, sink }) ? id[0] as string : null;
    }
    private void CloseMux(string channel) { if (channel != null) _connector.Equals(new object[] { "mux_close", channel }); }

    private static async ValueTask<int> ReadPrefixAsync(Stream input, Memory<byte> buffer, CancellationToken cancellation)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int count = await input.ReadAsync(buffer.Slice(offset), cancellation).ConfigureAwait(false);
            if (count == 0) return offset == 0 ? 0 : -1;
            offset += count;
        }
        return 1;
    }

    private static async ValueTask<bool> ReadExactAsync(Stream input, Memory<byte> buffer, CancellationToken cancellation)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int count = await input.ReadAsync(buffer.Slice(offset), cancellation).ConfigureAwait(false);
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
        if (_connector == null || _magic == null || ack.Length == 0 || taskOut.Length == 0) return false;
        // Binary HTTPDuplex Uplink: Magic[0..2] || 0x3F || 0x40 || Random(12B) + 8B BatchSeq + concatenated 25B frames
        if (wire.Length >= 24 && wire[0] == _magic[0] && wire[1] == _magic[1] && wire[2] == 0x3F && wire[3] == 0x40)
        {
            ack[0] = null;
            taskOut[0] = HandleBinaryUplinkAsync(wire, context);
            return true;
        }
        if (wire.Length < MinStatelessFrame) return false;
        var unpacked = new object[6];
        if (!_connector.Equals(new object[] { "_unpack_stateless", wire, Now(), unpacked })) return false;
        int mode = (int)unpacked[1];
        int flags = (int)unpacked[2];
        int reqSuite = (int)unpacked[3];
        byte[] trace = (byte[])unpacked[4];
        if (mode != 0 || (flags & 0x41) != 0x40) return false;
        try
        {
            var decodeOut = new object[1];
            if (!_connector.Equals(new object[] { "_decode_ntlv", unpacked[0], decodeOut }) || !(decodeOut[0] is Dictionary<string, object> request))
            {
                return RejectDuplex(context, ack, taskOut);
            }
            string operation = MapString(request, "op");
            string channel = MapString(request, "channel");
            if (operation != "duplex_open" || !ValidChannel(channel)) return RejectDuplex(context, ack, taskOut);
            request.TryGetValue("suites", out object suitesObj);
            byte[] clientSalt = MapBytes(request, "client_salt");
            bool reqRawBinary = MapBool(request, "raw_binary", false);
            DuplexFormat fmt = DuplexFormat.FromArray(format);
            bool rawBinary = reqRawBinary && fmt.Carrier == "raw_body" && fmt.Encoding == "raw";
            ack[0] = null;
            taskOut[0] = HandleDuplexDownlinkAsync(context, channel, fmt, rawBinary, suitesObj, clientSalt, reqSuite, trace, request);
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

    private Task HandleBinaryUplinkAsync(byte[] wire, HttpContext context)
    {
        string channel = Convert.ToHexString(wire, 0, 16).ToLowerInvariant();
        ulong batchSeq = BinaryPrimitives.ReadUInt64BigEndian(wire.AsSpan(16, 8));
        if (!_downlinks.TryGetValue(channel, out Downlink downlink) || string.IsNullOrEmpty(downlink.MuxChannel))
        {
            if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
            return Task.CompletedTask;
        }
        int okStatus = downlink.RawBinary ? StatusCodes.Status204NoContent : StatusCodes.Status200OK;
        if (batchSeq == ulong.MaxValue)
        {
            _downlinks.TryRemove(channel, out _);
            CloseMux(downlink.MuxChannel);
            downlink.Sink.Complete();
            if (!context.Response.HasStarted) context.Response.StatusCode = okStatus;
            return Task.CompletedTask;
        }
        int off = 24;
        while (off < wire.Length)
        {
            if (off + 9 > wire.Length)
            {
                if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
                return Task.CompletedTask;
            }
            uint payloadLen = BinaryPrimitives.ReadUInt32BigEndian(wire.AsSpan(off + 5, 4));
            if (payloadLen > 1048576 || off + MinSessionFrame + (long)payloadLen > wire.Length)
            {
                if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
                return Task.CompletedTask;
            }
            off += MinSessionFrame + (int)payloadLen;
        }
        byte[] batchBytes = new byte[wire.Length - 24];
        Buffer.BlockCopy(wire, 24, batchBytes, 0, batchBytes.Length);

        lock (downlink.UplinkLock)
        {
            if (batchSeq >= downlink.NextBatchSeq + ReorderCap)
            {
                if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
                return Task.CompletedTask;
            }
            if (batchSeq < downlink.NextBatchSeq || downlink.Reorder.ContainsKey(batchSeq))
            {
                if (!context.Response.HasStarted) context.Response.StatusCode = okStatus;
                return Task.CompletedTask;
            }
            if (batchSeq == downlink.NextBatchSeq)
            {
                var ready = new List<byte[]> { batchBytes };
                downlink.NextBatchSeq++;
                while (downlink.Reorder.Remove(downlink.NextBatchSeq, out byte[] buffered))
                {
                    ready.Add(buffered);
                    downlink.NextBatchSeq++;
                }
                for (int b = 0; b < ready.Count; b++)
                {
                    if (ready[b].Length > 0 && !FeedMux(downlink.MuxChannel, ready[b]))
                    {
                        CloseMux(downlink.MuxChannel);
                        downlink.Sink.Complete();
                        if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
                        return Task.CompletedTask;
                    }
                }
            }
            else
            {
                if (downlink.Reorder.Count >= ReorderCap)
                {
                    if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
                    return Task.CompletedTask;
                }
                downlink.Reorder[batchSeq] = batchBytes;
            }
        }
        if (!context.Response.HasStarted) context.Response.StatusCode = okStatus;
        return Task.CompletedTask;
    }

    private async Task HandleDuplexDownlinkAsync(HttpContext context, string channel, DuplexFormat format, bool rawBinary, object suitesObj, byte[] clientSalt, int reqSuite, byte[] trace, Dictionary<string, object> requestMap)
    {
        var sink = new ChannelSink();
        var downlink = new Downlink(sink, rawBinary && format.Status == StatusCodes.Status200OK);
        if (!_downlinks.TryAdd(channel, downlink))
        {
            if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
            return;
        }
        var idOut = new object[1];
        var respOut = new byte[1][];
        if (!_connector.Equals(new object[] { "mux_open_duplex", "http_duplex", idOut, sink, suitesObj, clientSalt, reqSuite, trace, respOut, requestMap })
            || !(idOut[0] is string muxChannel) || respOut[0] == null)
        {
            _downlinks.TryRemove(channel, out _);
            if (!context.Response.HasStarted) context.Response.StatusCode = StatusCodes.Status403Forbidden;
            return;
        }
        downlink.MuxChannel = muxChannel;
        try
        {
            context.Response.StatusCode = format.Status;
            context.Response.ContentType = rawBinary ? "application/octet-stream" : "text/event-stream";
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
            await context.Response.StartAsync(context.RequestAborted).ConfigureAwait(false);
            await WriteDuplexFrameAsync(context.Response.Body, respOut[0], format, rawBinary, context.RequestAborted).ConfigureAwait(false);
            await context.Response.Body.FlushAsync(context.RequestAborted).ConfigureAwait(false);

            ChannelReader<byte[]> reader = sink.Reader;
            while (await reader.WaitToReadAsync(context.RequestAborted).ConfigureAwait(false))
            {
                while (reader.TryRead(out byte[] frame))
                {
                    await WriteDuplexFrameAsync(context.Response.Body, frame, format, rawBinary, context.RequestAborted).ConfigureAwait(false);
                    sink.ReleaseBytes(frame.Length);
                }
                await context.Response.Body.FlushAsync(context.RequestAborted).ConfigureAwait(false);
            }
        }
        catch (OperationCanceledException) { }
        catch { }
        finally
        {
            _downlinks.TryRemove(channel, out _);
            CloseMux(muxChannel);
            sink.Complete();
        }
    }

    private static async ValueTask WriteDuplexFrameAsync(Stream output, byte[] wire, DuplexFormat format, bool rawBinary, CancellationToken ct)
    {
        if (rawBinary)
        {
            await output.WriteAsync(wire.AsMemory(), ct).ConfigureAwait(false);
            return;
        }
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
        await output.WriteAsync(record.AsMemory(), ct).ConfigureAwait(false);
    }

    private async Task HandleWebSocketAsync(HttpContext context, string auth, Func<Task> next)
    {
        if (!ValidateUpgrade(auth)) { if (next != null) await next().ConfigureAwait(false); return; }
        using WebSocket socket = await context.WebSockets.AcceptWebSocketAsync().ConfigureAwait(false);
        var sink = new ChannelSink();
        string channel = OpenMux("websocket", sink);
        if (channel == null) { socket.Abort(); return; }

        CancellationToken ct = context.RequestAborted;
        Task writerTask = PumpWebSocketWriterAsync(socket, sink, ct);
        byte[] recvBuf = ArrayPool<byte>.Shared.Rent(65536);
        try
        {
            while (socket.State == WebSocketState.Open && !ct.IsCancellationRequested)
            {
                ValueWebSocketReceiveResult first = await socket.ReceiveAsync(recvBuf.AsMemory(), ct).ConfigureAwait(false);
                if (first.MessageType == WebSocketMessageType.Close) break;
                if (first.MessageType != WebSocketMessageType.Binary) { socket.Abort(); return; }
                byte[] frame;
                if (first.EndOfMessage)
                {
                    if (first.Count > MaxWireFrame) { socket.Abort(); return; }
                    frame = new byte[first.Count];
                    Buffer.BlockCopy(recvBuf, 0, frame, 0, first.Count);
                }
                else
                {
                    using var message = new MemoryStream(first.Count * 2);
                    message.Write(recvBuf, 0, first.Count);
                    ValueWebSocketReceiveResult part = first;
                    while (!part.EndOfMessage)
                    {
                        part = await socket.ReceiveAsync(recvBuf.AsMemory(), ct).ConfigureAwait(false);
                        if (part.MessageType == WebSocketMessageType.Close) break;
                        if (part.MessageType != WebSocketMessageType.Binary || message.Length + part.Count > MaxWireFrame) { socket.Abort(); return; }
                        message.Write(recvBuf, 0, part.Count);
                    }
                    if (part.MessageType == WebSocketMessageType.Close) break;
                    frame = message.ToArray();
                }
                if (!FeedMux(channel, frame)) break;
            }
        }
        catch (OperationCanceledException) { }
        catch { }
        finally
        {
            ArrayPool<byte>.Shared.Return(recvBuf);
            CloseMux(channel);
            sink.Complete();
            try { await writerTask.ConfigureAwait(false); } catch { }
            try
            {
                if (socket.State == WebSocketState.Open || socket.State == WebSocketState.CloseReceived)
                {
                    await socket.CloseOutputAsync(WebSocketCloseStatus.NormalClosure, "complete", CancellationToken.None).ConfigureAwait(false);
                }
            }
            catch { }
        }
    }

    private static async Task PumpWebSocketWriterAsync(WebSocket socket, ChannelSink sink, CancellationToken ct)
    {
        try
        {
            ChannelReader<byte[]> reader = sink.Reader;
            while (await reader.WaitToReadAsync(ct).ConfigureAwait(false))
            {
                while (reader.TryRead(out byte[] wire))
                {
                    if (socket.State != WebSocketState.Open) return;
                    await socket.SendAsync(wire.AsMemory(), WebSocketMessageType.Binary, true, ct).ConfigureAwait(false);
                    sink.ReleaseBytes(wire.Length);
                }
            }
        }
        catch { sink.Complete(); }
    }

    private async Task HandleGRPCStreamAsync(HttpContext context, string auth, string responseContentType, bool grpcWeb, Func<Task> next)
    {
        if (!ValidateUpgrade(auth)) { if (next != null) await next().ConfigureAwait(false); return; }
        if (!grpcWeb && !HttpProtocol.IsHttp2(context.Request.Protocol)) { context.Response.StatusCode = 505; return; }
        context.Response.StatusCode = StatusCodes.Status200OK;
        context.Response.ContentType = responseContentType;
        context.Response.Headers["Cache-Control"] = "no-store, no-transform";
        context.Response.Headers["X-Accel-Buffering"] = "no";
        await context.Response.StartAsync(context.RequestAborted).ConfigureAwait(false);

        var sink = new ChannelSink();
        string channel = null;
        string grpcStatus = "0";
        Task writerTask = PumpGrpcWriterAsync(context.Response.Body, sink, context.RequestAborted);
        byte[] header = new byte[5];
        try
        {
            channel = OpenMux(grpcWeb ? "grpc_web" : "grpc", sink);
            await context.Response.Body.FlushAsync(context.RequestAborted).ConfigureAwait(false);
            if (channel == null) { grpcStatus = "13"; return; }
            while (true)
            {
                int prefixResult = await ReadPrefixAsync(context.Request.Body, header, context.RequestAborted).ConfigureAwait(false);
                if (prefixResult < 0) { grpcStatus = "3"; break; }
                if (prefixResult == 0) break;
                if (header[0] != 0) { grpcStatus = "3"; break; }
                int size = BinaryPrimitives.ReadInt32BigEndian(header.AsSpan(1, 4));
                if (size < MinSessionFrame || size > MaxWireFrame) { grpcStatus = "3"; break; }
                var wire = new byte[size];
                if (!await ReadExactAsync(context.Request.Body, wire, context.RequestAborted).ConfigureAwait(false)) { grpcStatus = "3"; break; }
                if (!FeedMux(channel, wire)) { grpcStatus = "13"; break; }
            }
        }
        catch (OperationCanceledException) { }
        catch { grpcStatus = "13"; }
        finally
        {
            if (channel != null) CloseMux(channel);
            sink.Complete();
            try { await writerTask.ConfigureAwait(false); } catch { }
            if (!context.RequestAborted.IsCancellationRequested)
            {
                try
                {
                    if (grpcWeb)
                    {
                        byte[] trailer = Encoding.ASCII.GetBytes("grpc-status: " + grpcStatus + "\r\n");
                        byte[] prefix = new byte[5];
                        prefix[0] = 0x80;
                        BinaryPrimitives.WriteInt32BigEndian(prefix.AsSpan(1, 4), trailer.Length);
                        await context.Response.Body.WriteAsync(prefix, context.RequestAborted).ConfigureAwait(false);
                        await context.Response.Body.WriteAsync(trailer, context.RequestAborted).ConfigureAwait(false);
                        await context.Response.Body.FlushAsync(context.RequestAborted).ConfigureAwait(false);
                    }
                    else
                    {
                        context.Response.AppendTrailer("grpc-status", grpcStatus);
                    }
                }
                catch { }
            }
        }
    }

    private static async Task PumpGrpcWriterAsync(Stream output, ChannelSink sink, CancellationToken ct)
    {
        byte[] prefix = new byte[5];
        try
        {
            ChannelReader<byte[]> reader = sink.Reader;
            while (await reader.WaitToReadAsync(ct).ConfigureAwait(false))
            {
                while (reader.TryRead(out byte[] wire))
                {
                    prefix[0] = 0;
                    BinaryPrimitives.WriteInt32BigEndian(prefix.AsSpan(1, 4), wire.Length);
                    await output.WriteAsync(prefix.AsMemory(), ct).ConfigureAwait(false);
                    await output.WriteAsync(wire.AsMemory(), ct).ConfigureAwait(false);
                    sink.ReleaseBytes(wire.Length);
                }
                await output.FlushAsync(ct).ConfigureAwait(false);
            }
        }
        catch { sink.Complete(); }
    }

    private void Shutdown()
    {
        foreach (string channel in _downlinks.Keys)
        {
            if (_downlinks.TryRemove(channel, out Downlink downlink))
            {
                CloseMux(downlink.MuxChannel);
                downlink.Sink.Complete();
            }
        }
        _connector = null;
    }

    private static string MapString(Dictionary<string, object> map, string key)
    {
        return map.TryGetValue(key, out object value) ? value as string ?? "" : "";
    }

    private static byte[] MapBytes(Dictionary<string, object> map, string key)
    {
        if (!map.TryGetValue(key, out object value) || value == null) return null;
        if (value is byte[] b) return b;
        if (value is string s) return Encoding.UTF8.GetBytes(s);
        return null;
    }

    private static bool MapBool(Dictionary<string, object> map, string key, bool fallback)
    {
        if (!map.TryGetValue(key, out object value) || value == null) return fallback;
        if (value is bool b) return b;
        string s = value as string;
        return s == "true" || s == "1";
    }

    private static bool ValidChannel(string channel)
    {
        if (channel.Length != 32) return false;
        foreach (char c in channel) if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
        return true;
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
        if ((carrier == "raw_body" && encoding == "raw") || (carrier != "raw_body" && carrier != "template"))
            encoded = Convert.ToBase64String(wire).Replace('+', '-').Replace('/', '_').TrimEnd('=');
        else if (encoding == "base64")
            encoded = Convert.ToBase64String(wire);
        else if (encoding == "hex")
            encoded = Convert.ToHexString(wire).ToLowerInvariant();
        else
            encoded = Convert.ToBase64String(wire).Replace('+', '-').Replace('/', '_').TrimEnd('=');
        return carrier == "template" ? format.Prefix + encoded + format.Suffix : encoded;
    }

    private sealed class Downlink
    {
        public readonly ChannelSink Sink;
        public readonly bool RawBinary;
        public string MuxChannel;
        public readonly object UplinkLock = new object();
        public ulong NextBatchSeq;
        public readonly Dictionary<ulong, byte[]> Reorder = new Dictionary<ulong, byte[]>();
        public Downlink(ChannelSink sink, bool rawBinary) { Sink = sink; RawBinary = rawBinary; }
    }

    // 100% non-blocking async sink backed by Channel<byte[]> + high/low watermark backpressure
    private sealed class ChannelSink
    {
        private readonly Channel<byte[]> _channel = Channel.CreateUnbounded<byte[]>(new UnboundedChannelOptions { SingleReader = true, SingleWriter = false });
        private long _queuedBytes;
        private int _paused;
        private volatile bool _closed;
        private Action _onWritable;

        public ChannelReader<byte[]> Reader => _channel.Reader;

        public void Complete()
        {
            _closed = true;
            _channel.Writer.TryComplete();
        }

        public void ReleaseBytes(int count)
        {
            long remaining = Interlocked.Add(ref _queuedBytes, -count);
            if (remaining <= LowWaterBytes && Interlocked.Exchange(ref _paused, 0) == 1)
            {
                Action cb = Volatile.Read(ref _onWritable);
                if (cb != null) Task.Run(cb);
            }
        }

        public override bool Equals(object value)
        {
            if (!(value is object[] args) || args.Length == 0) return false;
            string action = args[0] as string;
            if (action == "mux_eof") { Complete(); return true; }
            if (action == "mux_on_writable" && args.Length >= 2 && args[1] is Action cb)
            {
                Volatile.Write(ref _onWritable, cb);
                return true;
            }
            if (action == "mux_is_writable")
            {
                if (_closed) return false;
                if (Interlocked.Read(ref _queuedBytes) >= HighWaterBytes)
                {
                    Interlocked.Exchange(ref _paused, 1);
                    return false;
                }
                return true;
            }
            if (action != "mux_write" || args.Length < 2 || !(args[1] is byte[] wire)) return false;
            if (_closed) return false;
            long next = Interlocked.Add(ref _queuedBytes, wire.Length);
            if (next >= HighWaterBytes) Interlocked.Exchange(ref _paused, 1);
            if (!_channel.Writer.TryWrite(wire))
            {
                Interlocked.Add(ref _queuedBytes, -wire.Length);
                return false;
            }
            return true;
        }

        public override int GetHashCode() { return _channel.GetHashCode(); }
    }
}
