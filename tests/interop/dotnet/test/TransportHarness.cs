using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Http;
using System.Net.WebSockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using Microsoft.AspNetCore.Server.Kestrel.Core;
using NoOne.Management;

public static class TransportHarness
{
    private static object connector;
    private static Type connectorType;

    private static byte[] Map(Dictionary<string, object> value)
    {
        return (byte[])connectorType.GetMethod("EncodeMap").Invoke(null, new object[] { value });
    }

    private static Dictionary<string, object> DecodeMap(byte[] value)
    {
        return (Dictionary<string, object>)connectorType.GetMethod("DecodeMap").Invoke(null, new object[] { value });
    }

    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static string Upgrade(byte[] frame)
    {
        return Convert.ToBase64String(frame).TrimEnd('=').Replace('+', '-').Replace('/', '_');
    }

    private static byte[] Credit(uint amount)
    {
        return new byte[] { (byte)(amount >> 24), (byte)(amount >> 16), (byte)(amount >> 8), (byte)amount };
    }

    private static async Task<byte[]> ReceiveWebSocketFrame(WebSocket socket, CancellationToken cancellation)
    {
        using var message = new MemoryStream();
        var buffer = new byte[16384];
        while (true)
        {
            WebSocketReceiveResult result = await socket.ReceiveAsync(buffer, cancellation);
            if (result.MessageType == WebSocketMessageType.Close) return null;
            Require(result.MessageType == WebSocketMessageType.Binary, "WebSocket message type");
            message.Write(buffer, 0, result.Count);
            Require(message.Length <= 1048648, "WebSocket frame limit");
            if (result.EndOfMessage) return message.ToArray();
        }
    }

    private static async Task<bool> ReadExact(Stream stream, byte[] buffer, CancellationToken cancellation)
    {
        int offset = 0;
        while (offset < buffer.Length)
        {
            int count = await stream.ReadAsync(buffer, offset, buffer.Length - offset, cancellation);
            if (count == 0) return false;
            offset += count;
        }
        return true;
    }

    private static async Task<byte[]> ReceiveDuplexFrame(Stream stream, CancellationToken cancellation)
    {
        var eventData = new StringBuilder();
        var line = new MemoryStream();
        while (true)
        {
            int value = await Task.Run(() => stream.ReadByte(), cancellation);
            if (value < 0) return null;
            if (value != '\n')
            {
                if (value != '\r') line.WriteByte((byte)value);
                continue;
            }
            string text = Encoding.UTF8.GetString(line.ToArray());
            line.SetLength(0);
            if (text.Length == 0)
            {
                if (eventData.Length == 0) continue;
                string payload = eventData.ToString();
                string encoded = payload;
                const string marker = "\"data\":\"";
                int start = payload.IndexOf(marker, StringComparison.Ordinal);
                int end = start < 0 ? -1 : payload.LastIndexOf("\"}", StringComparison.Ordinal);
                if (start >= 0 && end > start) encoded = payload.Substring(start + marker.Length, end - start - marker.Length);
                encoded = encoded.Replace('-', '+').Replace('_', '/');
                return Convert.FromBase64String(encoded + new string('=', (4 - encoded.Length % 4) % 4));
            }
            if (text.StartsWith("data:", StringComparison.Ordinal))
            {
                if (eventData.Length > 0) eventData.Append('\n');
                eventData.Append(text.Substring(5).TrimStart(' '));
            }
        }
    }

    private static async Task PostDuplex(HttpClient client, string url, string channel, Version version, HttpVersionPolicy policy, CancellationToken cancellation, params byte[][] frames)
    {
        var control = new Dictionary<string, object> { { "op", "duplex_up" }, { "channel", channel }, { "frames", new List<object>(frames) } };
        byte[] wire = TestWire.Pack(connector, 0, Map(control), 0, 0, 0x40);
        using var request = new HttpRequestMessage(HttpMethod.Post, url);
        request.Version = version;
        request.VersionPolicy = policy;
        request.Content = new ByteArrayContent(wire);
        request.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
        using HttpResponseMessage response = await client.SendAsync(request, HttpCompletionOption.ResponseContentRead, cancellation);
        Require(response.IsSuccessStatusCode, "HTTPDuplex uplink status " + response.StatusCode);
        byte[] ackWire = await response.Content.ReadAsByteArrayAsync(cancellation);
        Require(ackWire[3] == 0x41, "HTTPDuplex uplink acknowledgement flags");
        var status = DecodeMap(TestWire.Unpack(connector, ackWire, 0, 0, 0));
        Require((string)status["status"] == "ok", "HTTPDuplex uplink acknowledgement status");
    }

    private static async Task ExerciseBusinessWebSocketFallback(string url, CancellationToken cancellation)
    {
        using var socket = new ClientWebSocket();
        socket.Options.SetRequestHeader("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0)));
        await socket.ConnectAsync(new Uri(url.Replace("http://", "ws://")), cancellation);
        var buffer = new byte[64];
        WebSocketReceiveResult message = await socket.ReceiveAsync(buffer, cancellation);
        Require(message.MessageType == WebSocketMessageType.Text && Encoding.UTF8.GetString(buffer, 0, message.Count) == "business-ws", "WebSocket authentication fallback");
        await socket.CloseOutputAsync(WebSocketCloseStatus.NormalClosure, "business fallback complete", cancellation);
    }

    private static async Task ExerciseWebSocket(string url, byte[] file, string path, string uploadPath, CancellationToken cancellation)
    {
        using var socket = new ClientWebSocket();
        socket.Options.SetRequestHeader("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "ver", 2 } }), 0, 0)));
        await socket.ConnectAsync(new Uri(url.Replace("http://", "ws://")), cancellation);
        ulong sendSequence = 1;
        ulong receiveSequence = 1;
        await socket.SendAsync(TestWire.Pack(connector, 2, Map(new Dictionary<string, object> { { "target", "fs.download" }, { "args", new Dictionary<string, object> { { "path", path } } } }), 1, sendSequence++), WebSocketMessageType.Binary, true, cancellation);
        using var downloaded = new MemoryStream();
        bool closed = false;
        while (!closed)
        {
            byte[] frame = await ReceiveWebSocketFrame(socket, cancellation);
            Require(frame != null, "WebSocket closed before download completed");
            int mode = frame[2] & 15;
            byte[] plain = TestWire.Unpack(connector, frame, mode, 1, receiveSequence++);
            if (mode == 3)
            {
                downloaded.Write(plain, 0, plain.Length);
                await socket.SendAsync(TestWire.Pack(connector, 4, Credit((uint)plain.Length), 1, sendSequence++), WebSocketMessageType.Binary, true, cancellation);
            }
            if (mode == 5) closed = true;
        }
        Require(downloaded.ToArray().SequenceEqual(file), "WebSocket downloaded content");
        byte[] uploadOpen = Map(new Dictionary<string, object> { { "target", "fs.upload" }, { "args", new Dictionary<string, object> { { "path", uploadPath }, { "allowed_roots", Path.GetDirectoryName(uploadPath) }, { "overwrite", true } } } });
        await socket.SendAsync(TestWire.Pack(connector, 2, uploadOpen, 3, sendSequence++), WebSocketMessageType.Binary, true, cancellation);
        byte[] expandWindow = await ReceiveWebSocketFrame(socket, cancellation);
        byte[] expandCredit = TestWire.Unpack(connector, expandWindow, 4, 3, receiveSequence++);
        Require(expandCredit.Length == 4, "WebSocket upload expand credit length");
        uint expanded = ((uint)expandCredit[0] << 24) | ((uint)expandCredit[1] << 16) | ((uint)expandCredit[2] << 8) | expandCredit[3];
        Require(expanded == 2097152 - 262144, "WebSocket upload expand credit amount");
        for (int offset = 0; offset < file.Length; offset += 65536)
        {
            int length = Math.Min(65536, file.Length - offset);
            byte[] chunk = new byte[length];
            Buffer.BlockCopy(file, offset, chunk, 0, length);
            bool final = offset + length == file.Length;
            await socket.SendAsync(TestWire.Pack(connector, 3, chunk, 3, sendSequence++, final ? 2 : 0), WebSocketMessageType.Binary, true, cancellation);
        }
        bool uploadClosed = false;
        while (!uploadClosed)
        {
            byte[] frame = await ReceiveWebSocketFrame(socket, cancellation);
            Require(frame != null, "WebSocket closed before upload completed");
            int mode = frame[2] & 15;
            byte[] plain = TestWire.Unpack(connector, frame, mode, 3, receiveSequence++);
            if (mode == 4)
            {
                Require(plain.Length == 4, "WebSocket upload receive credit length");
                uint granted = ((uint)plain[0] << 24) | ((uint)plain[1] << 16) | ((uint)plain[2] << 8) | plain[3];
                Require(granted >= 524288, "WebSocket upload receive credit threshold");
            }
            else if (mode == 5)
            {
                uploadClosed = true;
            }
            else
            {
                Require(false, "unexpected WebSocket upload response mode " + mode);
            }
        }
        Require(File.ReadAllBytes(uploadPath).SequenceEqual(file), "WebSocket uploaded content");
        await socket.CloseAsync(WebSocketCloseStatus.NormalClosure, "download and upload complete", cancellation);
    }

    private static async Task ExerciseDuplex(HttpClient client, string url, byte[] file, string path, Version version, HttpVersionPolicy policy, CancellationToken cancellation)
    {
        using var downRequest = new HttpRequestMessage(HttpMethod.Post, url);
        downRequest.Version = version;
        downRequest.VersionPolicy = policy;
        string channel = Guid.NewGuid().ToString("N");
        var downControl = new Dictionary<string, object> { { "op", "duplex_down" }, { "channel", channel } };
        downRequest.Content = new ByteArrayContent(TestWire.Pack(connector, 0, Map(downControl), 0, 0, 0x40));
        downRequest.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
        using HttpResponseMessage downResponse = await client.SendAsync(downRequest, HttpCompletionOption.ResponseHeadersRead, cancellation);
        Require(downResponse.IsSuccessStatusCode, "HTTPDuplex downlink status " + downResponse.StatusCode);
        Require(downResponse.Content.Headers.ContentType.MediaType == "text/event-stream", "HTTPDuplex SSE content type");
        Require(!downResponse.Headers.Contains("X-NNEP-Channel"), "HTTPDuplex custom response headers absent");
        ulong sendSequence = 1;
        ulong receiveSequence = 1;
        byte[] ping = TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0);
        byte[] open = TestWire.Pack(connector, 2, Map(new Dictionary<string, object> { { "target", "fs.download" }, { "args", new Dictionary<string, object> { { "path", path } } } }), 1, sendSequence++);
        Task initialBatch = PostDuplex(client, url, channel, version, policy, cancellation, ping, open);
        Stream body = await downResponse.Content.ReadAsStreamAsync(cancellation);
        using var downloaded = new MemoryStream();
        bool receivedPing = false;
        bool closed = false;
        while (!closed)
        {
            byte[] frame = await ReceiveDuplexFrame(body, cancellation);
            Require(frame != null, "HTTPDuplex closed before download completed");
            uint streamId = ((uint)frame[48] << 24) | ((uint)frame[49] << 16) | ((uint)frame[50] << 8) | frame[51];
            if (streamId == 0)
            {
                Dictionary<string, object> pong = DecodeMap(TestWire.Unpack(connector, frame, 0, 0, 0));
                Require((string)pong["status"] == "ok" && (string)pong["pong"] == "1", "HTTPDuplex Unary RPC");
                receivedPing = true;
                continue;
            }
            int mode = frame[2] & 15;
            byte[] plain = TestWire.Unpack(connector, frame, mode, 1, receiveSequence++);
            if (mode == 3)
            {
                downloaded.Write(plain, 0, plain.Length);
                await PostDuplex(client, url, channel, version, policy, cancellation, TestWire.Pack(connector, 4, Credit((uint)plain.Length), 1, sendSequence++));
            }
            if (mode == 5) closed = true;
        }
        Require(receivedPing, "HTTPDuplex microbatch Unary RPC missing");
        Require(downloaded.ToArray().SequenceEqual(file), "HTTPDuplex downloaded content");
        await initialBatch;
        await PostDuplex(client, url, channel, version, policy, cancellation, TestWire.Pack(connector, 5, new byte[0], 1, sendSequence++));
        using (var unknownUplink = new HttpRequestMessage(HttpMethod.Post, url))
        {
            unknownUplink.Version = version;
            unknownUplink.VersionPolicy = policy;
            var unknown = new Dictionary<string, object> { { "op", "duplex_up" }, { "channel", new string('0', 32) }, { "frames", new List<object>() } };
            unknownUplink.Content = new ByteArrayContent(TestWire.Pack(connector, 0, Map(unknown), 0, 0, 0x40));
            unknownUplink.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
            using HttpResponseMessage unknownResponse = await client.SendAsync(unknownUplink, cancellation);
            byte[] rejected = await unknownResponse.Content.ReadAsByteArrayAsync(cancellation);
            Require(rejected.Length < 72 || rejected[3] != 0x41, "HTTPDuplex unknown channel encrypted acknowledgement absent");
        }
        await body.DisposeAsync();
    }

    private static byte[] GRPCRecord(byte[] frame)
    {
        using var record = new MemoryStream();
        record.WriteByte(0);
        record.Write(Credit((uint)frame.Length), 0, 4);
        record.Write(frame, 0, frame.Length);
        return record.ToArray();
    }

    private static HttpRequestMessage GRPCRequest(string url, byte[] content)
    {
        var request = new HttpRequestMessage(HttpMethod.Post, url);
        request.Version = HttpVersion.Version20;
        request.VersionPolicy = HttpVersionPolicy.RequestVersionExact;
        request.Headers.Add("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "ver", 2 } }), 0, 0)));
        request.Headers.TryAddWithoutValidation("TE", "trailers");
        request.Content = new ByteArrayContent(content);
        request.Content.Headers.TryAddWithoutValidation("Content-Type", "application/grpc+nnep");
        return request;
    }

    private static async Task ExerciseGRPC(HttpClient client, string url, CancellationToken cancellation)
    {
        byte[] ping = TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0);
        using (var request = GRPCRequest(url, GRPCRecord(ping)))
        using (HttpResponseMessage response = await client.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellation))
        {
            byte[] body = await response.Content.ReadAsByteArrayAsync(cancellation);
            Require(response.IsSuccessStatusCode && response.Version == HttpVersion.Version20, "gRPC response status/protocol " + response.StatusCode + " " + response.Version);
            Require(body.Length > 5 && body[0] == 0, "gRPC response record");
            int length = (body[1] << 24) | (body[2] << 16) | (body[3] << 8) | body[4];
            Require(length >= 72 && body.Length == length + 5, "gRPC response record length");
            byte[] frame = new byte[length];
            Buffer.BlockCopy(body, 5, frame, 0, length);
            Dictionary<string, object> pong = DecodeMap(TestWire.Unpack(connector, frame, 0, 0, 0));
            Require((string)pong["status"] == "ok" && (string)pong["pong"] == "1", "gRPC Unary RPC response");
            Require(response.TrailingHeaders.TryGetValues("grpc-status", out IEnumerable<string> statuses) && statuses.Single() == "0", "gRPC success trailer");
        }
        foreach (byte[] invalidRecord in new byte[][] { new byte[] { 0, 0, 0, 0, 1 }, new byte[] { 0, 0 } })
        {
            using var request = GRPCRequest(url, invalidRecord);
            using HttpResponseMessage response = await client.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellation);
            byte[] body = await response.Content.ReadAsByteArrayAsync(cancellation);
            Require(response.IsSuccessStatusCode && response.Version == HttpVersion.Version20 && body.Length == 0, "invalid gRPC record HTTP response");
            Require(response.TrailingHeaders.TryGetValues("grpc-status", out IEnumerable<string> statuses) && statuses.Single() == "3", "invalid gRPC record trailer");
        }
    }

    private static HttpRequestMessage GRPCWebRequest(string url, byte[] content)
    {
        var request = new HttpRequestMessage(HttpMethod.Post, url);
        request.Version = HttpVersion.Version11;
        request.VersionPolicy = HttpVersionPolicy.RequestVersionExact;
        request.Headers.Add("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "ver", 2 } }), 0, 0)));
        request.Content = new ByteArrayContent(content);
        request.Content.Headers.TryAddWithoutValidation("Content-Type", "application/grpc-web+nnep");
        return request;
    }

    private static void RequireGRPCWebTrailer(byte[] body, int offset, string status)
    {
        Require(offset + 5 <= body.Length && body[offset] == 0x80, "gRPC-Web trailer record");
        int length = (body[offset + 1] << 24) | (body[offset + 2] << 16) | (body[offset + 3] << 8) | body[offset + 4];
        Require(length >= 0 && offset + 5 + length == body.Length, "gRPC-Web trailer record length");
        string trailer = Encoding.ASCII.GetString(body, offset + 5, length);
        Require(trailer == "grpc-status: " + status + "\r\n", "gRPC-Web trailer status " + status);
    }

    private static async Task ExerciseGRPCWeb(HttpClient client, string url, CancellationToken cancellation)
    {
        byte[] ping = TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0);
        using (var request = GRPCWebRequest(url, GRPCRecord(ping)))
        using (HttpResponseMessage response = await client.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellation))
        {
            byte[] body = await response.Content.ReadAsByteArrayAsync(cancellation);
            Require(response.IsSuccessStatusCode && response.Version == HttpVersion.Version11, "gRPC-Web response status/protocol " + response.StatusCode + " " + response.Version);
            Require(response.Content.Headers.ContentType.MediaType == "application/grpc-web+nnep", "gRPC-Web response content type");
            Require(body.Length > 5 && body[0] == 0, "gRPC-Web response record");
            int length = (body[1] << 24) | (body[2] << 16) | (body[3] << 8) | body[4];
            Require(length >= 72 && body.Length > length + 5, "gRPC-Web response record length");
            byte[] frame = new byte[length];
            Buffer.BlockCopy(body, 5, frame, 0, length);
            Dictionary<string, object> pong = DecodeMap(TestWire.Unpack(connector, frame, 0, 0, 0));
            Require((string)pong["status"] == "ok" && (string)pong["pong"] == "1", "gRPC-Web Unary RPC response");
            RequireGRPCWebTrailer(body, length + 5, "0");
        }
        foreach (byte[] invalidRecord in new byte[][] { new byte[] { 0, 0, 0, 0, 1 }, new byte[] { 0, 0 } })
        {
            using var request = GRPCWebRequest(url, invalidRecord);
            using HttpResponseMessage response = await client.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellation);
            byte[] body = await response.Content.ReadAsByteArrayAsync(cancellation);
            Require(response.IsSuccessStatusCode && response.Version == HttpVersion.Version11, "invalid gRPC-Web record HTTP response");
            RequireGRPCWebTrailer(body, 0, "3");
        }
    }

    private sealed class ChunkedContent : HttpContent
    {
        private readonly byte[] data;
        public ChunkedContent(byte[] data) { this.data = data; }
        protected override Task SerializeToStreamAsync(Stream stream, TransportContext context) { return stream.WriteAsync(data, 0, data.Length); }
        protected override bool TryComputeLength(out long length) { length = 0; return false; }
    }

    public static async Task<int> Main(string[] args)
    {
        string root = Path.Combine(Path.GetTempPath(), "noone-dotnet-transport-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(root);
        try
        {
            byte[] psk = new byte[32];
            for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(0x40 + i);
            byte[] site = new byte[12];
            for (int i = 0; i < site.Length; i++) site[i] = (byte)(0x80 + i);
            connector = NoOneMiddleware.CreateConnector(psk, site, File.ReadAllBytes(args[0]));
            connectorType = connector.GetType();
            NoOneMiddleware.Configure(connector);
            byte[] muxPayload = File.ReadAllBytes(args[1]);
            byte[] bridgePayload = File.ReadAllBytes(args[2]);
            byte[] muxDigest;
            byte[] bridgeDigest;
            using (var sha = System.Security.Cryptography.SHA256.Create())
            {
                muxDigest = sha.ComputeHash(muxPayload);
                bridgeDigest = sha.ComputeHash(bridgePayload);
            }
            var stage = new Dictionary<string, object> {
                { "op", "transport_stage" }, { "mux_payload", muxPayload }, { "mux_sha256", muxDigest },
                { "bridge_payload", bridgePayload }, { "bridge_sha256", bridgeDigest }
            };
            byte[] stageWire = TestWire.Pack(connector, 0, Map(stage), 0, 0);
            byte[][] stageHolder = new byte[1][];
            Require(connector.Equals(new object[] { "frame", stageWire, stageHolder, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() }), "transport stage frame");
            var stageResult = DecodeMap(TestWire.Unpack(connector, stageHolder[0], 0, 0, 0));
            Require((string)stageResult["status"] == "ok", "transport stage failed");
            string path = Path.Combine(root, "download.bin");
            byte[] file = new byte[300000];
            for (int i = 0; i < file.Length; i++) file[i] = (byte)(i * 31 + 7);
            File.WriteAllBytes(path, file);
            using var host = Host.CreateDefaultBuilder().ConfigureWebHostDefaults(web =>
            {
                web.UseUrls("http://127.0.0.1:0").ConfigureLogging(logging => logging.ClearProviders()).Configure(app =>
                {
                    app.UseWebSockets();
                    app.UseMiddleware<NoOneMiddleware>();
                    app.Run(async context =>
                    {
                        if (context.WebSockets.IsWebSocketRequest)
                        {
                            using var businessSocket = await context.WebSockets.AcceptWebSocketAsync();
                            await businessSocket.SendAsync(Encoding.UTF8.GetBytes("business-ws"), WebSocketMessageType.Text, true, context.RequestAborted);
                            await businessSocket.CloseAsync(WebSocketCloseStatus.NormalClosure, "business fallback", context.RequestAborted);
                            return;
                        }
                        using var body = new MemoryStream();
                        await context.Request.Body.CopyToAsync(body);
                        context.Response.StatusCode = 200;
                        await context.Response.WriteAsync("business:" + Encoding.UTF8.GetString(body.ToArray()));
                    });
                });
            }).Build();
            await host.StartAsync();
            try
            {
                string url = host.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
                using var cancellation = new CancellationTokenSource(TimeSpan.FromSeconds(args.Length > 1 ? 5 : 30));
                using var client = new HttpClient();
                using HttpResponseMessage fallback = await client.PostAsync(url, new StringContent("ordinary"), cancellation.Token);
                string fallbackBody = await fallback.Content.ReadAsStringAsync();
                Require(fallback.IsSuccessStatusCode && fallbackBody == "business:ordinary", "business fallback " + fallback.StatusCode + " " + fallbackBody);
                using var wrongMode = new HttpRequestMessage(HttpMethod.Post, url);
                wrongMode.Headers.Add("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0)));
                wrongMode.Content = new StringContent("ordinary-upgrade");
                using HttpResponseMessage wrongModeResponse = await client.SendAsync(wrongMode, cancellation.Token);
                string wrongModeBody = await wrongModeResponse.Content.ReadAsStringAsync(cancellation.Token);
                Require(wrongModeResponse.IsSuccessStatusCode && wrongModeBody == "business:ordinary-upgrade", "non-handshake upgrade must reach the business pipeline");
                byte[] oversized = new byte[1048649];
                for (int i = 0; i < oversized.Length; i++) oversized[i] = (byte)'a';
                using HttpResponseMessage oversizedResponse = await client.PostAsync(url, new ChunkedContent(oversized), cancellation.Token);
                string oversizedBody = await oversizedResponse.Content.ReadAsStringAsync(cancellation.Token);
                Require(oversizedResponse.IsSuccessStatusCode && oversizedBody.Length == oversized.Length + 9 && oversizedBody.StartsWith("business:"), "bounded chunked request fallback");
                using var unary = new HttpRequestMessage(HttpMethod.Post, url);
                unary.Content = new ByteArrayContent(TestWire.Pack(connector, 0, Map(new Dictionary<string, object> { { "op", "ping" } }), 0, 0));
                using HttpResponseMessage unaryResponse = await client.SendAsync(unary, cancellation.Token);
                byte[] unaryFrame = await unaryResponse.Content.ReadAsByteArrayAsync(cancellation.Token);
                Dictionary<string, object> pong = DecodeMap(TestWire.Unpack(connector, unaryFrame, 0, 0, 0));
                Require((string)pong["status"] == "ok" && (string)pong["pong"] == "1", "Unary RPC response");
                await ExerciseBusinessWebSocketFallback(url, cancellation.Token);
                await ExerciseWebSocket(url, file, path, Path.Combine(root, "upload.bin"), cancellation.Token);
                await ExerciseDuplex(client, url, file, path, HttpVersion.Version11, HttpVersionPolicy.RequestVersionOrLower, cancellation.Token);
                await ExerciseGRPCWeb(client, url, cancellation.Token);
                Console.WriteLine("Verified Unary RPC, business fallback, authenticated WebSocket download/upload/window, HTTP/1.1 HTTPDuplex microbatch/download/window and gRPC-Web success/error trailers");
                AppContext.SetSwitch("System.Net.Http.SocketsHttpHandler.Http2UnencryptedSupport", true);
                using var http2Host = Host.CreateDefaultBuilder().ConfigureWebHostDefaults(web =>
                {
                    web.UseUrls("http://127.0.0.1:0")
                        .ConfigureKestrel(options => options.ConfigureEndpointDefaults(listen => listen.Protocols = HttpProtocols.Http2))
                        .ConfigureLogging(logging => logging.ClearProviders())
                        .Configure(app => app.UseMiddleware<NoOneMiddleware>());
                }).Build();
                await http2Host.StartAsync();
                try
                {
                    string http2Url = http2Host.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
                    await ExerciseDuplex(client, http2Url, file, path, HttpVersion.Version20, HttpVersionPolicy.RequestVersionExact, cancellation.Token);
                    await ExerciseGRPC(client, http2Url, cancellation.Token);
                    Console.WriteLine("Verified HTTP/2 HTTPDuplex and gRPC success/error trailers over real Kestrel h2c endpoints");
                }
                finally { await http2Host.StopAsync(); }
                return 0;
            }
            finally { await host.StopAsync(); }
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
        finally { Directory.Delete(root, true); }
    }
}
