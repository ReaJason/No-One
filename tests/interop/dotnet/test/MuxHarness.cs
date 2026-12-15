using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Threading.Tasks;

public sealed class MuxSink
{
    public readonly List<byte[]> Frames = new List<byte[]>();
    public bool EOF;
    public bool RejectWindow;
    public override bool Equals(object value)
    {
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        if (args[0] as string == "mux_eof") { EOF = true; return true; }
        if (RejectWindow && args[0] as string == "mux_write" && (((byte[])args[1])[2] & 15) == 4) return false;
        if (args[0] as string == "mux_write") { Frames.Add((byte[])args[1]); return true; }
        return false;
    }
    public override int GetHashCode() { return Frames.Count; }
}

public static class MuxHarness
{
    private static byte[] Frame(object connector, int mode, byte[] payload, uint stream, ulong seq)
    {
        return TestWire.Pack(connector, mode, payload, stream, seq);
    }

    private static bool FeedWithin(object connector, string channel, byte[] wire)
    {
        Task<bool> feed = Task.Factory.StartNew(() => connector.Equals(new object[] { "mux_feed", channel, wire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() }));
        if (!feed.Wait(TimeSpan.FromSeconds(10))) throw new InvalidOperationException("mux feed did not consume pending download data");
        return feed.Result;
    }

    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static void VerifyWindowedDownload(object connector, Assembly loaded)
    {
        string path = Path.Combine(Path.GetTempPath(), "noone-dotnet-mux-window-" + Guid.NewGuid().ToString("N"));
        byte[] file = new byte[300000];
        for (int i = 0; i < file.Length; i++) file[i] = (byte)(i * 31 + 7);
        File.WriteAllBytes(path, file);
        object[] id = new object[1];
        MuxSink sink = new MuxSink();
        Require(connector.Equals(new object[] { "mux_open", "http", id, sink }), "windowed download mux open");
        string channel = (string)id[0];
        try
        {
            var open = new Dictionary<string, object> {
                { "target", "fs.download" }, { "args", new Dictionary<string, object> { { "path", path } } }
            };
            byte[] openWire = Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { open }), 1, 1);
            Require(FeedWithin(connector, channel, openWire), "windowed download open");
            int initialCount = sink.Frames.Count;
            Require(initialCount >= 1 && initialCount <= 4, "initial send window frame count " + initialCount);
            using var downloaded = new MemoryStream();
            for (int i = 0; i < initialCount; i++)
            {
                byte[] data = TestWire.Unpack(connector, sink.Frames[i], 3, 1, (ulong)(i + 1));
                downloaded.Write(data, 0, data.Length);
            }
            Require(downloaded.Length == 262144, "initial send window bytes " + downloaded.Length);
            Require(FeedWithin(connector, channel, Frame(connector, 4, new byte[] { 0, 0, 0, 1 }, 1, 2)), "one-byte download credit");
            Require(sink.Frames.Count == initialCount + 1, "one-byte download frame count " + sink.Frames.Count);
            byte[] one = TestWire.Unpack(connector, sink.Frames[initialCount], 3, 1, (ulong)(initialCount + 1));
            Require(one.Length == 1, "one-byte download chunk");
            downloaded.Write(one, 0, one.Length);
            Require(FeedWithin(connector, channel, Frame(connector, 4, new byte[] { 0, 0, 0xff, 0xff }, 1, 3)), "pending download credit");
            Require(sink.Frames.Count >= initialCount + 3, "pending download completion frame count " + sink.Frames.Count);
            for (int i = initialCount + 1; i < sink.Frames.Count - 1; i++)
            {
                byte[] remainder = TestWire.Unpack(connector, sink.Frames[i], 3, 1, (ulong)(i + 1));
                downloaded.Write(remainder, 0, remainder.Length);
            }
            TestWire.Unpack(connector, sink.Frames[sink.Frames.Count - 1], 5, 1, (ulong)sink.Frames.Count);
            Require(downloaded.ToArray().SequenceEqual(file), "windowed download content");
        }
        finally
        {
            connector.Equals(new object[] { "mux_close", channel });
            File.Delete(path);
        }
    }

    private static void VerifyEmptyDownload(object connector, Assembly loaded)
    {
        string path = Path.Combine(Path.GetTempPath(), "noone-dotnet-mux-empty-" + Guid.NewGuid().ToString("N"));
        File.WriteAllBytes(path, new byte[0]);
        object[] id = new object[1];
        MuxSink sink = new MuxSink();
        Require(connector.Equals(new object[] { "mux_open", "http", id, sink }), "empty download mux open");
        string channel = (string)id[0];
        try
        {
            var open = new Dictionary<string, object> {
                { "target", "fs.download" }, { "args", new Dictionary<string, object> { { "path", path } } }
            };
            byte[] openWire = Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { open }), 1, 1);
            Require(FeedWithin(connector, channel, openWire), "empty download open");
            Require(sink.Frames.Count == 1, "empty download must close without a data frame");
            TestWire.Unpack(connector, sink.Frames[0], 5, 1, 1);
        }
        finally
        {
            connector.Equals(new object[] { "mux_close", channel });
            File.Delete(path);
        }
    }

    private static void VerifyPluginExitStreams(object connector, Assembly loaded, string pluginPath)
    {
        Require(File.Exists(pluginPath), "cmd.exec plugin fixture missing: " + pluginPath);
        var load = new Dictionary<string, object> {
            { "op", "plugin_load" }, { "plugin_id", "cmd.exec" }, { "plugin_ver", "1.0.0" }, { "payload", File.ReadAllBytes(pluginPath) }
        };
        byte[] loadWire = Frame(connector, 0, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { load }), 0, 0);
        byte[] loadResponse = (byte[])loaded.GetType("NoOneConnector").GetMethod("HandleInboundFrame").Invoke(connector, new object[] { loadWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        var loadResult = (Dictionary<string, object>)loaded.GetType("NoOneConnector").GetMethod("DecodeMap").Invoke(null, new object[] { TestWire.Unpack(connector, loadResponse, 0, 0, 0) });
        Require((string)loadResult["status"] == "ok", "cmd.exec plugin load");
        object[] id = new object[1];
        MuxSink sink = new MuxSink();
        Require(connector.Equals(new object[] { "mux_open", "http", id, sink }), "command stream mux open");
        string channel = (string)id[0];
        try
        {
            bool windows = Path.DirectorySeparatorChar == '\\';
            string shell = windows ? "cmd" : "sh";
            var failureOpen = new Dictionary<string, object> {
                { "target", "cmd.exec" }, { "args", new Dictionary<string, object> { { "cmd", windows ? "exit /b 7" : "exit 7" }, { "shell", shell } } }
            };
            Require(FeedWithin(connector, channel, Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { failureOpen }), 1, 1)), "nonzero command stream");
            Require(sink.Frames.Count == 1, "nonzero command stream must reset without close");
            byte[] resetPayload = TestWire.Unpack(connector, sink.Frames[0], 6, 1, 1);
            var reset = (Dictionary<string, object>)loaded.GetType("NoOneConnector").GetMethod("DecodeMap").Invoke(null, new object[] { resetPayload });
            Require((sink.Frames[0][3] & 0x10) != 0 && (string)reset["code"] == "stream_failed" && ((string)reset["message"]).Contains("7"), "nonzero command reset details");
            var successOpen = new Dictionary<string, object> {
                { "target", "cmd.exec" }, { "args", new Dictionary<string, object> { { "cmd", windows ? "exit /b 0" : "exit 0" }, { "shell", shell } } }
            };
            Require(FeedWithin(connector, channel, Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { successOpen }), 3, 2)), "successful command stream");
            Require(sink.Frames.Count == 2, "successful command stream must close without reset");
            TestWire.Unpack(connector, sink.Frames[1], 5, 3, 2);
        }
        finally { connector.Equals(new object[] { "mux_close", channel }); }
    }

    public static int Main(string[] args)
    {
        byte[] assembly = File.ReadAllBytes(args[0]);
        Assembly loaded = Assembly.Load(assembly);
        byte[] psk = new byte[32];
        for (int i = 0; i < psk.Length; i++) psk[i] = (byte)(0x40 + i);
        byte[] site = new byte[12];
        for (int i = 0; i < site.Length; i++) site[i] = (byte)(0x80 + i);
        object connector = Activator.CreateInstance(loaded.GetType("NoOneConnector", true), new object[] { psk, site, 7 });
        byte[] muxBytes = File.ReadAllBytes(args[2]);
        byte[] muxDigest;
        using (var sha = System.Security.Cryptography.SHA256.Create()) muxDigest = sha.ComputeHash(muxBytes);
        var stage = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", muxBytes }, { "mux_sha256", muxDigest } };
        byte[] stageWire = TestWire.Pack(connector, 0, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { stage }), 0, 0);
        byte[] stageResponse = (byte[])loaded.GetType("NoOneConnector").GetMethod("HandleInboundFrame").Invoke(connector, new object[] { stageWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
        var stageResult = (Dictionary<string, object>)loaded.GetType("NoOneConnector").GetMethod("DecodeMap").Invoke(null, new object[] { TestWire.Unpack(connector, stageResponse, 0, 0, 0) });
        if ((string)stageResult["status"] != "ok") throw new InvalidOperationException("transport stage failed: " + stageResult["error"]);
        object[] id = new object[1];
        MuxSink sink = new MuxSink();
        if (!connector.Equals(new object[] { "mux_open", "http", id, sink })) return 2;
        string channel = (string)id[0];
        string temp = Path.Combine(Path.GetTempPath(), "noone-dotnet-mux.bin");
        File.WriteAllBytes(temp, new byte[] { 0, 1, 2, 3, 4, 5, 0xfe, 0xff });
        Dictionary<string, object> open = new Dictionary<string, object> {
            { "target", "fs.download" }, { "args", new Dictionary<string, object> { { "path", temp } } }
        };
        byte[] openWire = Frame(connector, 2, (byte[])connector.GetType().GetMethod("EncodeMap").Invoke(null, new object[] { open }), 1, 1);
        if (!connector.Equals(new object[] { "mux_feed", channel, openWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 3;
        if (sink.Frames.Count != 2) return 4;
        byte[] downloaded = TestWire.Unpack(connector, sink.Frames[0], 3, 1, 1);
        if (downloaded.Length != 8 || downloaded[0] != 0 || downloaded[7] != 0xff) return 12;
        TestWire.Unpack(connector, sink.Frames[1], 5, 1, 2);
        if (connector.Equals(new object[] { "mux_feed", channel, openWire, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 5;
        if (!sink.EOF) return 6;
        VerifyWindowedDownload(connector, loaded);
        VerifyEmptyDownload(connector, loaded);
        string pluginPath = args.Length > 1 ? Path.GetFullPath(args[1]) : Path.Combine(Path.GetDirectoryName(Path.GetFullPath(args[0])), "plugins", "CmdExecPlugin.dll");
        VerifyPluginExitStreams(connector, loaded, pluginPath);
        object[] otherId = new object[1];
        if (!connector.Equals(new object[] { "mux_open", "http", otherId, new MuxSink() })) return 7;
        if ((string)otherId[0] == channel) return 8;
        if (!connector.Equals(new object[] { "mux_close", otherId[0] })) return 9;
        string uploadDirectory = Path.Combine(Path.GetTempPath(), "noone-dotnet-mux-upload-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(uploadDirectory);
        try
        {
            object[] uploadId = new object[1];
            MuxSink uploadSink = new MuxSink();
            if (!connector.Equals(new object[] { "mux_open", "http", uploadId, uploadSink })) return 13;
            Dictionary<string, object> uploadOpen = new Dictionary<string, object> {
                { "target", "fs.upload" }, { "args", new Dictionary<string, object> { { "path", Path.Combine(uploadDirectory, "upload.bin") }, { "allowed_roots", uploadDirectory } } }
            };
            byte[] uploadFrame = Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { uploadOpen }), 3, 1);
            if (!connector.Equals(new object[] { "mux_feed", uploadId[0], uploadFrame, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 14;
            if (!connector.Equals(new object[] { "mux_feed", uploadId[0], Frame(connector, 3, new byte[] { 1, 2, 3 }, 3, 2), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 15;
            if (Directory.GetFiles(uploadDirectory, ".noone-upload-*.tmp").Length != 1) return 16;
            if (!connector.Equals(new object[] { "mux_close", uploadId[0] })) return 17;
            if (Directory.GetFiles(uploadDirectory).Length != 0) return 18;
            object[] resetId = new object[1];
            MuxSink resetSink = new MuxSink();
            if (!connector.Equals(new object[] { "mux_open", "http", resetId, resetSink })) return 19;
            if (!connector.Equals(new object[] { "mux_feed", resetId[0], Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { uploadOpen }), 3, 1), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 20;
            if (!connector.Equals(new object[] { "mux_feed", resetId[0], Frame(connector, 3, new byte[] { 1, 2, 3 }, 3, 2), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 21;
            if (!connector.Equals(new object[] { "mux_feed", resetId[0], Frame(connector, 6, new byte[0], 3, 3), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 22;
            if (Directory.GetFiles(uploadDirectory).Length != 0) return 23;
            object[] windowId = new object[1];
            MuxSink windowSink = new MuxSink();
            if (!connector.Equals(new object[] { "mux_open", "http", windowId, windowSink })) return 24;
            if (!connector.Equals(new object[] { "mux_feed", windowId[0], Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { uploadOpen }), 3, 1), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 25;
            if (windowSink.Frames.Count != 1) return 25;
            byte[] grantPayload = TestWire.Unpack(connector, windowSink.Frames[0], 4, 3, 1);
            uint granted = ((uint)grantPayload[0] << 24) | ((uint)grantPayload[1] << 16) | ((uint)grantPayload[2] << 8) | grantPayload[3];
            if (granted != 2097152 - 262144) return 25;
            byte[] fullWindow = new byte[262144];
            windowSink.RejectWindow = true;
            // Fill the expanded 2 MiB upload window while SendWindow is rejected; the 2nd chunk hits the 512 KiB threshold and fails SendWindow,
            // leaving unacked bytes counted until the 2 MiB receive window is exceeded on the 9th chunk.
            for (ulong seq = 2; seq <= 9; seq++)
            {
                bool ok = connector.Equals(new object[] { "mux_feed", windowId[0], Frame(connector, 3, fullWindow, 3, seq), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
                if (seq == 2 && !ok) return 26;
                if (seq >= 3 && ok) return 26;
            }
            windowSink.RejectWindow = false;
            if (!connector.Equals(new object[] { "mux_feed", windowId[0], Frame(connector, 3, new byte[1], 3, 10), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 27;
            byte[] resetFrame = windowSink.Frames[windowSink.Frames.Count - 1];
            if ((resetFrame[3] & 0x10) == 0) return 29;
            byte[] resetPayload = TestWire.Unpack(connector, resetFrame, 6, 3, 9);
            var resetMap = (Dictionary<string, object>)loaded.GetType("NoOneConnector").GetMethod("DecodeMap").Invoke(null, new object[] { resetPayload });
            if ((string)resetMap["code"] != "window_violation") return 30;
            if (Directory.GetFiles(uploadDirectory).Length != 0) return 28;
            object[] echoId = new object[1];
            MuxSink echoSink = new MuxSink();
            if (!connector.Equals(new object[] { "mux_open", "http", echoId, echoSink })) return 31;
            var echoOpen = new Dictionary<string, object> { { "target", "echo" }, { "args", new Dictionary<string, object>() } };
            if (!connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 2, (byte[])loaded.GetType("NoOneConnector").GetMethod("EncodeMap").Invoke(null, new object[] { echoOpen }), 1, 1), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 32;
            echoSink.Frames.Clear();
            if (!connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 3, new byte[262144], 1, 2), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 37;
            ulong echoFrames = (ulong)echoSink.Frames.Count;
            if (echoFrames < 2 || echoFrames > 5) return 36;
            echoSink.Frames.Clear();
            DateTime queueStarted = DateTime.UtcNow;
            bool queued = connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 3, new byte[] { 42 }, 1, 3), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
            if (!queued || DateTime.UtcNow - queueStarted > TimeSpan.FromSeconds(2) || echoSink.Frames.Count != 0)
            {
                Console.Error.WriteLine("H6: zero-window input blocked FeedMux instead of entering the bounded pending queue");
                return 33;
            }
            if (!connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 4, new byte[] { 0, 0, 0, 1 }, 1, 4), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() })) return 38;
            if (echoSink.Frames.Count != 2) return 39;
            byte[] resumed = TestWire.Unpack(connector, echoSink.Frames[0], 3, 1, echoFrames + 1);
            if (resumed.Length != 1 || resumed[0] != 42) return 40;
            TestWire.Unpack(connector, echoSink.Frames[1], 4, 1, echoFrames + 2);
            queued = connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 3, new byte[] { 43 }, 1, 5), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
            if (!queued) return 41;
            bool halfClosed = connector.Equals(new object[] { "mux_feed", echoId[0], Frame(connector, 5, new byte[0], 1, 6), (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds() });
            if (!halfClosed) return 34;
            TestWire.Unpack(connector, echoSink.Frames[echoSink.Frames.Count - 1], 5, 1, echoFrames + 3);
            if (!connector.Equals(new object[] { "mux_close", echoId[0] })) return 35;
            Console.WriteLine("Verified mux sequence, channel isolation, EOF, windowed residual and empty downloads, command exit reset/close, upload cancellation, receive window, nonblocking backpressure and half close");
        }
        finally { Directory.Delete(uploadDirectory, true); File.Delete(temp); }
        return 0;
    }
}
