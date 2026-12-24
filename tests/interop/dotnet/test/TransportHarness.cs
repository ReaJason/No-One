using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Http;
using System.Net.WebSockets;
using System.Security.Cryptography;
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

    private static byte[] Map(Dictionary<string, object> value) => (byte[])connectorType.GetMethod("EncodeMap").Invoke(null, new object[] { value });
    private static Dictionary<string, object> DecodeMap(byte[] value) => (Dictionary<string, object>)connectorType.GetMethod("DecodeMap").Invoke(null, new object[] { value });
    private static void Require(bool condition, string message) { if (!condition) throw new InvalidOperationException(message); }
    private static string Upgrade(byte[] frame) => Convert.ToBase64String(frame).TrimEnd('=').Replace('+', '-').Replace('/', '_');
    private static byte[] Credit(uint amount) => new byte[] { (byte)(amount >> 24), (byte)(amount >> 16), (byte)(amount >> 8), (byte)amount };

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
            if (result.EndOfMessage) return message.ToArray();
        }
    }

    private static async Task<byte[]> ReadExactAsync(Stream stream, int len, CancellationToken ct)
    {
        byte[] buf = new byte[len];
        int off = 0;
        while (off < len)
        {
            int n = await stream.ReadAsync(buf.AsMemory(off, len - off), ct);
            if (n == 0) return null;
            off += n;
        }
        return buf;
    }

    private static async Task<byte[]> ReadRawBinaryFrameAsync(Stream stream, bool stateless, CancellationToken ct)
    {
        int hdrLen = stateless ? 48 : 9;
        byte[] hdr = await ReadExactAsync(stream, hdrLen, ct);
        if (hdr == null) return null;
        int plen = stateless ? ((hdr[5] << 16) | (hdr[6] << 8) | hdr[7]) : (int)TestWire.R32(hdr, 5);
        byte[] rest = await ReadExactAsync(stream, plen + 16, ct);
        if (rest == null) return null;
        byte[] full = new byte[hdrLen + rest.Length];
        Buffer.BlockCopy(hdr, 0, full, 0, hdrLen);
        Buffer.BlockCopy(rest, 0, full, hdrLen, rest.Length);
        return full;
    }

    private static byte[] MakeBinaryUplink(byte[] token, ulong batchSeq, params byte[][] frames)
    {
        int total = 24;
        foreach (byte[] f in frames) total += f.Length;
        byte[] buf = new byte[total];
        Buffer.BlockCopy(token, 0, buf, 0, 16);
        TestWire.W64(buf, 16, batchSeq);
        int off = 24;
        foreach (byte[] f in frames) { Buffer.BlockCopy(f, 0, buf, off, f.Length); off += f.Length; }
        return buf;
    }

    private static async Task ExerciseWebSocket(string url, byte[] file, string path, string uploadPath, CancellationToken cancellation)
    {
        using var socket = new ClientWebSocket();
        socket.Options.SetRequestHeader("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "ver", 4 } }))));
        await socket.ConnectAsync(new Uri(url.Replace("http://", "ws://")), cancellation);

        byte[] clientSalt = new byte[16];
        RandomNumberGenerator.Fill(clientSalt);
        byte[] sessionOpen = TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "op", "session_open" }, { "suites", new byte[] { 1, 2 } }, { "client_salt", clientSalt } }));
        await socket.SendAsync(sessionOpen, WebSocketMessageType.Binary, true, cancellation);
        byte[] openResp = await ReceiveWebSocketFrame(socket, cancellation);
        var openMap = DecodeMap(TestWire.Unpack(connector, openResp, 1));
        Require((string)openMap["status"] == "ok", "WS session_open ok");
        var codec = new TestWire.SessionCodec(connector, (byte)Convert.ToInt32(openMap["suite"]), clientSalt, (byte[])openMap["server_salt"]);

        byte[] dlArgs = Map(new Dictionary<string, object> { { "path", path } });
        await socket.SendAsync(codec.Seal(2, 1, TestWire.BuildGenericOpen("fs.download", dlArgs)), WebSocketMessageType.Binary, true, cancellation);
        using var downloaded = new MemoryStream();
        bool closed = false;
        while (!closed)
        {
            byte[] frame = await ReceiveWebSocketFrame(socket, cancellation);
            Require(frame != null, "WS closed early");
            byte[] plain = codec.Open(frame, out int mode, out int flags, out uint sid);
            Require(sid == 1, "WS download sid");
            if (mode == 3)
            {
                downloaded.Write(plain, 0, plain.Length);
                await socket.SendAsync(codec.Seal(4, 1, Credit((uint)plain.Length)), WebSocketMessageType.Binary, true, cancellation);
            }
            else if (mode == 5) closed = true;
        }
        Require(downloaded.ToArray().SequenceEqual(file), "WS downloaded content");

        byte[] ulArgs = Map(new Dictionary<string, object> { { "path", uploadPath }, { "allowed_roots", Path.GetDirectoryName(uploadPath) }, { "overwrite", true } });
        await socket.SendAsync(codec.Seal(2, 3, TestWire.BuildGenericOpen("fs.upload", ulArgs)), WebSocketMessageType.Binary, true, cancellation);
        byte[] expandPlain = codec.Open(await ReceiveWebSocketFrame(socket, cancellation), out int em, out _, out uint esid);
        Require(em == 4 && esid == 3 && expandPlain.Length == 4, "WS upload window expand");
        for (int offset = 0; offset < file.Length; offset += 65536)
        {
            int len = Math.Min(65536, file.Length - offset);
            bool final = offset + len == file.Length;
            await socket.SendAsync(codec.Seal(3, 3, file[offset..(offset + len)], final ? 0x02 : 0), WebSocketMessageType.Binary, true, cancellation);
        }
        bool ulClosed = false;
        while (!ulClosed)
        {
            byte[] plain = codec.Open(await ReceiveWebSocketFrame(socket, cancellation), out int mode, out _, out uint sid);
            Require(sid == 3, "WS upload sid");
            if (mode == 5) ulClosed = true;
            else Require(mode == 4, "unexpected WS upload mode " + mode);
        }
        Require(File.ReadAllBytes(uploadPath).SequenceEqual(file), "WS uploaded content");
        await socket.CloseAsync(WebSocketCloseStatus.NormalClosure, "complete", cancellation);
    }

    private static async Task ExerciseDuplex(HttpClient client, string url, byte[] file, string path, Version version, HttpVersionPolicy policy, CancellationToken cancellation)
    {
        byte[] magic = (byte[])connectorType.GetField("_magic", System.Reflection.BindingFlags.Instance | System.Reflection.BindingFlags.NonPublic).GetValue(connector);
        byte[] token = new byte[16];
        RandomNumberGenerator.Fill(token);
        token[0] = magic[0]; token[1] = magic[1]; token[2] = 0x3F; token[3] = 0x40;
        string channel = Convert.ToHexString(token).ToLowerInvariant();
        byte[] clientSalt = new byte[16];
        RandomNumberGenerator.Fill(clientSalt);

        using var downReq = new HttpRequestMessage(HttpMethod.Post, url) { Version = version, VersionPolicy = policy };
        var openMap = new Dictionary<string, object> {
            { "op", "duplex_open" }, { "channel", channel }, { "suites", new byte[] { 1, 2 } }, { "client_salt", clientSalt }, { "raw_binary", true }
        };
        downReq.Content = new ByteArrayContent(TestWire.Pack(connector, 0, Map(openMap), 0x40));
        downReq.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
        using HttpResponseMessage downResp = await client.SendAsync(downReq, HttpCompletionOption.ResponseHeadersRead, cancellation);
        Require(downResp.IsSuccessStatusCode && downResp.Content.Headers.ContentType.MediaType == "application/octet-stream", "HTTPDuplex raw_binary downlink");
        Stream body = await downResp.Content.ReadAsStreamAsync(cancellation);
        byte[] hsWire = await ReadRawBinaryFrameAsync(body, true, cancellation);
        var hsResp = DecodeMap(TestWire.Unpack(connector, hsWire, 1));
        var codec = new TestWire.SessionCodec(connector, (byte)Convert.ToInt32(hsResp["suite"]), clientSalt, (byte[])hsResp["server_salt"]);

        ulong batchSeq = 0;
        async Task PostBatch(params byte[][] frames)
        {
            using var req = new HttpRequestMessage(HttpMethod.Post, url) { Version = version, VersionPolicy = policy };
            req.Content = new ByteArrayContent(MakeBinaryUplink(token, batchSeq++, frames));
            req.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
            using HttpResponseMessage r = await client.SendAsync(req, cancellation);
            Require(r.IsSuccessStatusCode, "HTTPDuplex uplink status " + r.StatusCode);
        }

        byte[] dlArgs = Map(new Dictionary<string, object> { { "path", path } });
        await PostBatch(codec.Seal(2, 1, TestWire.BuildGenericOpen("fs.download", dlArgs)));
        using var downloaded = new MemoryStream();
        bool closed = false;
        while (!closed)
        {
            byte[] frame = await ReadRawBinaryFrameAsync(body, false, cancellation);
            Require(frame != null, "HTTPDuplex closed early");
            byte[] plain = codec.Open(frame, out int mode, out _, out uint sid);
            if (mode == 3 && sid == 1)
            {
                downloaded.Write(plain, 0, plain.Length);
                await PostBatch(codec.Seal(4, 1, Credit((uint)plain.Length)));
            }
            else if (mode == 5 && sid == 1) closed = true;
        }
        Require(downloaded.ToArray().SequenceEqual(file), "HTTPDuplex downloaded content");
        using var closeReq = new HttpRequestMessage(HttpMethod.Post, url) { Version = version, VersionPolicy = policy };
        closeReq.Content = new ByteArrayContent(MakeBinaryUplink(token, ulong.MaxValue));
        closeReq.Content.Headers.TryAddWithoutValidation("Content-Type", "application/octet-stream");
        using HttpResponseMessage cr = await client.SendAsync(closeReq, cancellation);
        Require(cr.IsSuccessStatusCode, "HTTPDuplex close sentinel");
    }

    private static byte[] GRPCRecord(byte[] frame)
    {
        byte[] rec = new byte[5 + frame.Length];
        rec[0] = 0;
        TestWire.W32(rec, 1, (uint)frame.Length);
        Buffer.BlockCopy(frame, 0, rec, 5, frame.Length);
        return rec;
    }

    private static async Task ExerciseGRPC(HttpClient client, string url, bool grpcWeb, CancellationToken cancellation)
    {
        byte[] clientSalt = new byte[16];
        RandomNumberGenerator.Fill(clientSalt);
        byte[] sessionOpen = TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "op", "session_open" }, { "suites", new byte[] { 1, 2 } }, { "client_salt", clientSalt } }));

        using var req = new HttpRequestMessage(HttpMethod.Post, url)
        {
            Version = grpcWeb ? HttpVersion.Version11 : HttpVersion.Version20,
            VersionPolicy = HttpVersionPolicy.RequestVersionExact
        };
        req.Headers.Add("X-NNEP-Upgrade", Upgrade(TestWire.Pack(connector, 1, Map(new Dictionary<string, object> { { "ver", 4 } }))));
        if (!grpcWeb) req.Headers.TryAddWithoutValidation("TE", "trailers");
        req.Content = new ByteArrayContent(GRPCRecord(sessionOpen));
        req.Content.Headers.TryAddWithoutValidation("Content-Type", grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
        using HttpResponseMessage resp = await client.SendAsync(req, HttpCompletionOption.ResponseHeadersRead, cancellation);
        byte[] body = await resp.Content.ReadAsByteArrayAsync(cancellation);
        Require(resp.IsSuccessStatusCode && body.Length > 5 && body[0] == 0, "gRPC response");
        int len = (int)TestWire.R32(body, 1);
        var hsResp = DecodeMap(TestWire.Unpack(connector, body[5..(5 + len)], 1));
        Require((string)hsResp["status"] == "ok", "gRPC session_open status");
        if (!grpcWeb) Require(resp.TrailingHeaders.TryGetValues("grpc-status", out var st) && st.Single() == "0", "gRPC trailer");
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
            var stage = new Dictionary<string, object> {
                { "op", "transport_stage" },
                { "mux_payload", muxPayload }, { "mux_sha256", SHA256.HashData(muxPayload) },
                { "bridge_payload", bridgePayload }, { "bridge_sha256", SHA256.HashData(bridgePayload) }
            };
            byte[][] stageHolder = new byte[1][];
            Require(connector.Equals(new object[] { "frame", TestWire.Pack(connector, 0, Map(stage)), stageHolder, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() }), "transport stage frame");
            Require((string)DecodeMap(TestWire.Unpack(connector, stageHolder[0], 0))["status"] == "ok", "transport stage failed");

            string path = Path.Combine(root, "download.bin");
            byte[] file = new byte[300000];
            for (int i = 0; i < file.Length; i++) file[i] = (byte)(i * 31 + 7);
            File.WriteAllBytes(path, file);

            using var host = Host.CreateDefaultBuilder().ConfigureWebHostDefaults(web =>
            {
                web.UseUrls("http://127.0.0.1:0").ConfigureLogging(l => l.ClearProviders()).Configure(app =>
                {
                    app.UseWebSockets();
                    app.UseMiddleware<NoOneMiddleware>();
                    app.Run(async ctx => { ctx.Response.StatusCode = 200; await ctx.Response.WriteAsync("business"); });
                });
            }).Build();
            await host.StartAsync();
            try
            {
                string url = host.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
                using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(30));
                using var client = new HttpClient();
                await ExerciseWebSocket(url, file, path, Path.Combine(root, "upload.bin"), cts.Token);
                await ExerciseDuplex(client, url, file, path, HttpVersion.Version11, HttpVersionPolicy.RequestVersionOrLower, cts.Token);
                await ExerciseGRPC(client, url, true, cts.Token);

                AppContext.SetSwitch("System.Net.Http.SocketsHttpHandler.Http2UnencryptedSupport", true);
                using var h2Host = Host.CreateDefaultBuilder().ConfigureWebHostDefaults(web =>
                {
                    web.UseUrls("http://127.0.0.1:0")
                        .ConfigureKestrel(o => o.ConfigureEndpointDefaults(l => l.Protocols = HttpProtocols.Http2))
                        .ConfigureLogging(l => l.ClearProviders())
                        .Configure(app => app.UseMiddleware<NoOneMiddleware>());
                }).Build();
                await h2Host.StartAsync();
                try
                {
                    string h2Url = h2Host.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
                    await ExerciseDuplex(client, h2Url, file, path, HttpVersion.Version20, HttpVersionPolicy.RequestVersionExact, cts.Token);
                    await ExerciseGRPC(client, h2Url, false, cts.Token);
                }
                finally { await h2Host.StopAsync(); }
                Console.WriteLine("Verified NNEP/4.0 Kestrel WebSocket, raw_binary HTTPDuplex (H1/H2), gRPC and gRPC-Web");
                return 0;
            }
            finally { await host.StopAsync(); }
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
        finally { Directory.Delete(root, true); }
    }
}
