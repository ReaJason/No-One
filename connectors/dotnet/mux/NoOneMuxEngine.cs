using System;
using System.Collections.Generic;
using System.IO;
using System.Text;

public sealed class NoOneMuxEngine
{
    private const int ModeUnaryRPC = 0;
    private const int ModeHandshake = 1;
    private const int ModeStreamOpen = 2;
    private const int ModeStreamData = 3;
    private const int ModeStreamWindow = 4;
    private const int ModeStreamClose = 5;
    private const int ModeStreamReset = 6;
    private const int ModeKeepalive = 7;
    private const int FlagResponse = 1;
    private const int FlagFIN = 2;
    private const int FlagError = 16;
    private const long InitialWindow = 262144;
    private const long UploadReceiveWindow = 2097152;
    private const long UploadWindowThreshold = 524288;
    private const int MaxBufferedStreamBytes = 1048576;
    private const long MaxSendWindow = 16777216;
    private const int MaxStreamChunk = 262144;

    private sealed class PendingChunk
    {
        public byte[] Data;
        public int Offset;
        public uint ReceiveCredit;
    }

    private sealed class LogicalStream
    {
        public uint Id;
        public byte[] Trace;
        public string Target;
        public Dictionary<string, object> Args;
        public string Path;
        public long Offset;
        public long SendWindow = InitialWindow;
        public long ReceiveWindow = InitialWindow;
        public long ReceiveBytes;
        public long ConsumedUnacked;
        public bool RemoteClosed;
        public bool LocalClosed;
        public bool ReadEnd;
        public bool Streaming;
        public byte[] PendingData;
        public int PendingOffset;
        public bool PendingEnd;
        public readonly Queue<PendingChunk> PendingChunks = new Queue<PendingChunk>();
        public int PendingBytes;
        public bool PendingStreaming;
        public bool CloseAfterPending;
        public FileStream Upload;
        public string TemporaryPath;
    }

    private sealed class MuxSession
    {
        public string Id;
        public object Sink;
        public byte[] Salt;
        public ulong SendSeq;
        public ulong RecvSeq;
        public readonly object SendLock = new object();
        public readonly Dictionary<uint, LogicalStream> Streams = new Dictionary<uint, LogicalStream>();
    }

    private object _owner;
    private readonly object _sync = new object();
    private readonly Dictionary<string, MuxSession> _sessions = new Dictionary<string, MuxSession>(StringComparer.Ordinal);

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        string action = args[0] as string;
        if (action == "mux_init" && args.Length == 2 && _owner == null)
        {
            if (args[1] == null) return false;
            _owner = args[1];
            return true;
        }
        if (action == "mux_shutdown") { Shutdown(); return true; }
        if (action == "create_ashx_bridge") return false;
        if (_owner == null) return false;
        if (action == "mux_open" && args.Length >= 4) return OpenMux(args[1] as string, args[2] as object[], args[3]);
        if (action == "mux_feed" && args.Length >= 3) return FeedMux(args[1] as string, args[2] as byte[], args.Length > 3 && args[3] is int ? (int)args[3] : 0);
        if (action == "mux_close" && args.Length >= 2) return CloseMux(args[1] as string);
        return false;
    }

    public override int GetHashCode() { return _sessions.Count; }

    private bool Call(object[] args) { return _owner.Equals(args); }
    private void Random(byte[] bytes) { Call(new object[] { "_random", bytes }); }
    private static string Hex(byte[] bytes) { StringBuilder text = new StringBuilder(bytes.Length * 2); foreach (byte b in bytes) text.Append(b.ToString("x2")); return text.ToString(); }
    private Dictionary<string, object> DecodeMap(byte[] data) { object[] output = new object[1]; return Call(new object[] { "_decode_ntlv", data, output }) ? output[0] as Dictionary<string, object> : null; }
    private byte[] EncodeMapFrame(Dictionary<string, object> map) { byte[][] output = new byte[1][]; return Call(new object[] { "_encode_ntlv", map, output }) ? output[0] : null; }
    private Dictionary<string, object> ReadFile(Dictionary<string, object> args) { object[] output = new object[1]; return Call(new object[] { "_file_read", args, output }) ? output[0] as Dictionary<string, object> : null; }
    private bool WithinRoots(string path, string roots) { return Call(new object[] { "_is_allowed_file", path, roots }); }
    private byte[] Stream0Frame(int mode, byte[] plain, byte[] trace, int now) { byte[][] output = new byte[1][]; return Call(new object[] { "_handle_stream0", mode, plain, trace, now, output }) ? output[0] : null; }
    private byte[] Pack(int mode, int flags, uint stream, byte[] trace, byte[] data, byte[] nonce) { byte[][] output = new byte[1][]; return Call(new object[] { "_pack", mode, flags, stream, trace, nonce, data, output }) ? output[0] : null; }
    private bool Unpack(byte[] wire, int now, MuxSession session, out byte[] plain, out int mode, out int flags, out uint stream, out byte[] trace, out byte[] nonce)
    {
        object[] sequence = new object[2];
        object[] output = new object[7];
        lock (session)
        {
            sequence[0] = session.Salt;
            sequence[1] = session.RecvSeq;
            if (!Call(new object[] { "_unpack", wire, now, sequence, output })) { plain = null; mode = 0; flags = 0; stream = 0; trace = null; nonce = null; return false; }
            session.Salt = (byte[])sequence[0];
            session.RecvSeq = (ulong)sequence[1];
        }
        plain = (byte[])output[0]; mode = (int)output[1]; flags = (int)output[2]; stream = (uint)output[3]; trace = (byte[])output[4]; nonce = (byte[])output[5];
        return true;
    }
    private byte[] NextNonce(MuxSession session)
    {
        byte[] nonce = new byte[12];
        lock (session)
        {
            Buffer.BlockCopy(session.Salt, 0, nonce, 0, 4);
            session.SendSeq++;
            nonce[4] = (byte)(session.SendSeq >> 56); nonce[5] = (byte)(session.SendSeq >> 48); nonce[6] = (byte)(session.SendSeq >> 40); nonce[7] = (byte)(session.SendSeq >> 32);
            nonce[8] = (byte)(session.SendSeq >> 24); nonce[9] = (byte)(session.SendSeq >> 16); nonce[10] = (byte)(session.SendSeq >> 8); nonce[11] = (byte)session.SendSeq;
        }
        return nonce;
    }
    private void Shutdown()
    {
        string[] ids;
        lock (_sync) { ids = new List<string>(_sessions.Keys).ToArray(); }
        for (int i = 0; i < ids.Length; i++) CloseMux(ids[i]);
    }

    private bool OpenMux(string transport, object[] idOut, object sink)
    {
        if (transport == null || idOut == null || idOut.Length < 1 || sink == null) return false;
        byte[] channel = new byte[16]; Random(channel);
        MuxSession entry = new MuxSession(); entry.Id = Hex(channel); entry.Sink = sink;
        byte[] salt = new byte[4]; Random(salt); entry.Salt = salt;
        lock (_sync) _sessions[entry.Id] = entry;
        idOut[0] = entry.Id;
        return true;
    }

    private bool FeedMux(string id, byte[] wire, int now)
    {
        MuxSession entry;
        lock (_sync) if (!_sessions.TryGetValue(id, out entry)) return false;
        byte[] plain, trace, nonce; int mode, flags; uint stream;
        if (!Unpack(wire, now, entry, out plain, out mode, out flags, out stream, out trace, out nonce)) { CloseMux(id); return false; }
        if (stream == 0)
        {
            if (mode != ModeUnaryRPC && mode != ModeHandshake && mode != ModeKeepalive) return false;
            byte[] response = Stream0Frame(mode, plain, trace, now);
            return response != null && WriteMux(entry, response);
        }
        if (mode == ModeStreamOpen)
        {
            Dictionary<string, object> open = DecodeMap(plain);
            if (open == null) return false;
            lock (entry) { if (entry.Streams.Count >= 16 || entry.Streams.ContainsKey(stream)) return false; }
            LogicalStream logical = new LogicalStream { Id = stream, Trace = trace, Target = GetString(open, "target"), Args = GetMap(open, "args") ?? new Dictionary<string, object>() };
            lock (entry) entry.Streams[stream] = logical;
            if (logical.Target == "fs.download" || logical.Target == "log.tail")
            {
                logical.Path = GetString(logical.Args, "path");
                logical.Offset = GetLong(logical.Args, "offset", 0);
                if (logical.Path.Length == 0 || logical.Offset < 0) return ResetStream(entry, stream, trace, "invalid_argument", "path and nonnegative offset are required");
                return PumpDownload(entry, logical);
            }
            if (logical.Target == "fs.upload") return ReceiveUpload(entry, logical, null, false);
            if (logical.Target == "echo") return true;
            object plugin = FindStreamPlugin(logical.Target, logical.Args);
            if (plugin == null) return ResetStream(entry, stream, trace, "plugin_not_staged", "stream plugin not staged");
            var sink = new StreamPluginSink(this, entry, logical);
            if (!plugin.Equals(new object[] { "stream", logical.Target, logical.Args, sink })) return ResetStream(entry, stream, trace, "stream_failed", "plugin stream execution failed");
            return sink.Finish();
        }
        LogicalStream current;
        lock (entry) { if (!entry.Streams.TryGetValue(stream, out current)) return mode == ModeStreamClose || mode == ModeStreamReset; }
        if (mode == ModeStreamData)
        {
            if (current.Target == "fs.upload") return ReceiveUpload(entry, current, plain, (flags & FlagFIN) != 0);
            if (current.Target == "echo")
            {
                if (current.ReceiveBytes + plain.Length > 262144) return ResetStream(entry, stream, trace, "window_violation", "stream receive window exceeded");
                current.ReceiveBytes += plain.Length;
                if (!QueueStreamData(entry, current, plain, true)) return ResetStream(entry, stream, trace, "stream_backpressure", "stream pending output exceeded 1 MiB");
                if ((flags & FlagFIN) != 0) return CloseStream(entry, current);
                return true;
            }
            return ResetStream(entry, stream, trace, "unsupported_stream", "stream does not accept input");
        }
        if (mode == ModeStreamWindow && plain.Length == 4)
        {
            uint credit = ReadBE32(plain, 0);
            lock (entry) { current.SendWindow = Math.Min(MaxSendWindow, current.SendWindow + credit); }
            if (!PumpPendingStream(entry, current)) return false;
            return PumpDownload(entry, current);
        }
        if (mode == ModeStreamClose)
        {
            if (current.Target == "fs.upload") return ReceiveUpload(entry, current, null, true);
            lock (entry) { current.RemoteClosed = true; }
            return CloseStream(entry, current);
        }
        if (mode == ModeStreamReset) { RemoveStream(entry, current, true); return true; }
        return false;
    }

    private bool PumpDownload(MuxSession entry, LogicalStream stream)
    {
        lock (entry)
        {
            if (stream.Streaming || stream.LocalClosed || stream.RemoteClosed || stream.Target != "fs.download" && stream.Target != "log.tail") return true;
            stream.Streaming = true;
        }
        try
        {
            while (true)
            {
                int count;
                bool load;
                lock (entry)
                {
                    if (stream.RemoteClosed || !entry.Streams.ContainsKey(stream.Id)) return true;
                    count = (int)Math.Min(MaxStreamChunk, stream.SendWindow);
                    load = stream.PendingData == null;
                }
                if (count <= 0) return true;
                if (load)
                {
                    Dictionary<string, object> args = new Dictionary<string, object>(stream.Args);
                    args["path"] = stream.Path;
                    args["offset"] = stream.Offset;
                    args["length"] = MaxStreamChunk;
                    Dictionary<string, object> result = ReadFile(args);
                    if (result == null) return false;
                    if (GetString(result, "status") != "ok") return ResetStream(entry, stream.Id, stream.Trace, GetString(result, "error_code"), GetString(result, "error"));
                    lock (entry)
                    {
                        if (stream.PendingData == null)
                        {
                            stream.PendingData = GetBytes(result, "content") ?? new byte[0];
                            stream.PendingEnd = GetBool(result, "eof", true);
                            stream.Offset = GetLong(result, "next_offset", stream.Offset + stream.PendingData.Length);
                        }
                    }
                }
                byte[] data;
                int offset;
                bool close = false;
                lock (entry)
                {
                    if (stream.RemoteClosed || !entry.Streams.ContainsKey(stream.Id)) return true;
                    data = stream.PendingData;
                    offset = stream.PendingOffset;
                    if (data.Length == offset)
                    {
                        stream.PendingData = null;
                        stream.PendingOffset = 0;
                        stream.ReadEnd = stream.PendingEnd;
                        if (!stream.ReadEnd) return true;
                        close = true;
                    }
                    else
                    {
                        count = Math.Min(count, Math.Min((int)Math.Min(MaxStreamChunk, stream.SendWindow), data.Length - offset));
                        if (count <= 0) return true;
                        stream.PendingOffset += count;
                        stream.SendWindow -= count;
                        if (stream.PendingOffset == data.Length)
                        {
                            stream.PendingData = null;
                            stream.PendingOffset = 0;
                            stream.ReadEnd = stream.PendingEnd;
                        }
                    }
                }
                if (close) return CloseStream(entry, stream);
                byte[] chunk;
                if (offset == 0 && count == data.Length) chunk = data;
                else { chunk = new byte[count]; Buffer.BlockCopy(data, offset, chunk, 0, count); }
                if (!WriteStream(entry, ModeStreamData, stream.Id, stream.Trace, chunk, 0)) return false;
                if (stream.ReadEnd) return CloseStream(entry, stream);
            }
        }
        finally { lock (entry) stream.Streaming = false; }
    }

    private bool ReceiveUpload(MuxSession entry, LogicalStream stream, byte[] data, bool final)
    {
        if (stream.RemoteClosed || stream.ReceiveBytes + (data == null ? 0 : data.Length) > stream.ReceiveWindow) return ResetStream(entry, stream.Id, stream.Trace, "window_violation", "stream receive window exceeded");
        stream.ReceiveBytes += data == null ? 0 : data.Length;
        try
        {
            bool expanded = false;
            if (stream.Upload == null)
            {
                string path = GetString(stream.Args, "path");
                if (path.Length == 0 || !WithinRoots(path, GetString(stream.Args, "allowed_roots"))) return ResetStream(entry, stream.Id, stream.Trace, "permission_denied", "path outside allowed_roots");
                path = Path.GetFullPath(path);
                if (!GetBool(stream.Args, "overwrite", false) && File.Exists(path)) return ResetStream(entry, stream.Id, stream.Trace, "file_exists", "upload target already exists");
                if (Directory.Exists(path)) return ResetStream(entry, stream.Id, stream.Trace, "invalid_argument", "upload target is a directory");
                string parent = Path.GetDirectoryName(path);
                if (parent.Length == 0 || !Directory.Exists(parent)) return ResetStream(entry, stream.Id, stream.Trace, "path_not_found", "parent directory does not exist");
                stream.TemporaryPath = Path.Combine(parent, ".noone-upload-" + Guid.NewGuid().ToString("N") + ".tmp");
                stream.Upload = new FileStream(stream.TemporaryPath, FileMode.CreateNew, FileAccess.Write, FileShare.None);
                stream.Path = path;
                if (!final && stream.ReceiveWindow < UploadReceiveWindow)
                {
                    stream.ReceiveWindow = UploadReceiveWindow;
                    expanded = true;
                }
            }
            if (expanded && !SendWindow(entry, stream, (uint)(UploadReceiveWindow - InitialWindow))) return false;
            if (data != null && data.Length > 0) stream.Upload.Write(data, 0, data.Length);
            if (final)
            {
                stream.Upload.Dispose();
                stream.Upload = null;
                stream.RemoteClosed = true;
                if (File.Exists(stream.Path)) File.Delete(stream.Path);
                File.Move(stream.TemporaryPath, stream.Path);
                stream.TemporaryPath = null;
                if (!CloseStream(entry, stream)) return false;
            }
            if (final) return true;
            long consumed = data == null ? 0 : data.Length;
            if (consumed == 0) return true;
            stream.ConsumedUnacked += consumed;
            if (stream.ConsumedUnacked < UploadWindowThreshold) return true;
            uint credit = (uint)stream.ConsumedUnacked;
            bool sent = SendWindow(entry, stream, credit);
            if (sent)
            {
                stream.ReceiveBytes -= credit;
                stream.ConsumedUnacked = 0;
            }
            return sent;
        }
        catch (Exception ex)
        {
            return ResetStream(entry, stream.Id, stream.Trace, "write_failed", ex.GetType().Name + ": " + ex.Message);
        }
    }

    private bool SendWindow(MuxSession entry, LogicalStream stream, uint consumed)
    {
        if (consumed == 0) return true;
        byte[] credit = new byte[4];
        WriteBE32(credit, 0, consumed);
        return WriteStream(entry, ModeStreamWindow, stream.Id, stream.Trace, credit, 0);
    }

    private bool WriteStreamData(MuxSession entry, LogicalStream stream, byte[] data)
    {
        return QueueStreamData(entry, stream, data, false);
    }

    private bool QueueStreamData(MuxSession entry, LogicalStream stream, byte[] data, bool creditOnSend)
    {
        if (data == null) return false;
        if (data.Length == 0) return true;
        lock (entry)
        {
            if (stream.LocalClosed || stream.RemoteClosed || !entry.Streams.ContainsKey(stream.Id)) return false;
            if (stream.PendingBytes + data.Length > MaxBufferedStreamBytes) return false;
            stream.PendingChunks.Enqueue(new PendingChunk { Data = (byte[])data.Clone(), ReceiveCredit = creditOnSend ? (uint)data.Length : 0 });
            stream.PendingBytes += data.Length;
        }
        return PumpPendingStream(entry, stream);
    }

    private bool PumpPendingStream(MuxSession entry, LogicalStream stream)
    {
        lock (entry)
        {
            if (stream.PendingStreaming) return true;
            if (stream.LocalClosed || stream.RemoteClosed || !entry.Streams.ContainsKey(stream.Id)) return true;
            stream.PendingStreaming = true;
        }
        try
        {
            while (true)
            {
                PendingChunk chunk = null;
                byte[] data = null;
                bool close = false;
                lock (entry)
                {
                    if (stream.RemoteClosed || !entry.Streams.ContainsKey(stream.Id))
                    {
                        stream.PendingStreaming = false;
                        return true;
                    }
                    if (stream.PendingChunks.Count == 0)
                    {
                        stream.PendingStreaming = false;
                        close = stream.CloseAfterPending && !stream.LocalClosed;
                        if (!close) return true;
                    }
                    else if (stream.SendWindow <= 0)
                    {
                        stream.PendingStreaming = false;
                        return true;
                    }
                    else
                    {
                        chunk = stream.PendingChunks.Peek();
                        int count = (int)Math.Min(MaxStreamChunk, Math.Min(stream.SendWindow, chunk.Data.Length - chunk.Offset));
                        data = new byte[count];
                        Buffer.BlockCopy(chunk.Data, chunk.Offset, data, 0, count);
                        chunk.Offset += count;
                        stream.PendingBytes -= count;
                        stream.SendWindow -= count;
                        if (chunk.Offset == chunk.Data.Length) stream.PendingChunks.Dequeue();
                    }
                }
                if (close) return CloseStream(entry, stream);
                if (!WriteStream(entry, ModeStreamData, stream.Id, stream.Trace, data, 0))
                {
                    lock (entry) stream.PendingStreaming = false;
                    return false;
                }
                if (chunk.Offset == chunk.Data.Length && chunk.ReceiveCredit > 0)
                {
                    lock (entry) stream.ReceiveBytes = Math.Max(0, stream.ReceiveBytes - chunk.ReceiveCredit);
                    if (!SendWindow(entry, stream, chunk.ReceiveCredit))
                    {
                        lock (entry) stream.PendingStreaming = false;
                        return false;
                    }
                }
            }
        }
        catch
        {
            lock (entry) stream.PendingStreaming = false;
            return false;
        }
    }

    private bool CloseStream(MuxSession entry, LogicalStream stream)
    {
        lock (entry)
        {
            if (stream.LocalClosed) return true;
            if (stream.RemoteClosed)
            {
                stream.PendingChunks.Clear();
                stream.PendingBytes = 0;
                stream.CloseAfterPending = false;
            }
            else if (stream.PendingBytes > 0 || stream.PendingStreaming)
            {
                stream.CloseAfterPending = true;
                return true;
            }
            stream.LocalClosed = true;
        }
        bool result = WriteStream(entry, ModeStreamClose, stream.Id, stream.Trace, new byte[0], FlagFIN);
        if (stream.RemoteClosed || stream.Target == "fs.upload") RemoveStream(entry, stream, false);
        return result;
    }

    private static void RemoveStream(MuxSession entry, LogicalStream stream, bool deleteUpload)
    {
        lock (entry)
        {
            entry.Streams.Remove(stream.Id);
            stream.PendingChunks.Clear();
            stream.PendingBytes = 0;
        }
        if (stream.Upload != null) stream.Upload.Dispose();
        if (deleteUpload && stream.TemporaryPath != null && File.Exists(stream.TemporaryPath)) File.Delete(stream.TemporaryPath);
        stream.Upload = null;
    }

    private sealed class StreamPluginSink
    {
        private readonly NoOneMuxEngine owner;
        private readonly MuxSession entry;
        private readonly LogicalStream stream;
        private bool finished;
        public StreamPluginSink(NoOneMuxEngine owner, MuxSession session, LogicalStream logical) { this.owner = owner; entry = session; stream = logical; }
        public bool Finish()
        {
            if (finished) return true;
            finished = true;
            return owner.CloseStream(entry, stream);
        }
        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length < 2) return false;
            string action = args[0] as string;
            if (action == "fin")
            {
                long exitCode = 0;
                if (args.Length > 1 && args[1] != null)
                {
                    object exitValue = args[1];
                    if (exitValue is byte[]) exitValue = Encoding.UTF8.GetString((byte[])exitValue);
                    try { exitCode = Convert.ToInt64(exitValue, System.Globalization.CultureInfo.InvariantCulture); }
                    catch { exitCode = -1; }
                }
                if (exitCode == 0) return Finish();
                if (finished) return true;
                finished = true;
                return owner.ResetStream(entry, stream.Id, stream.Trace, "stream_failed", "plugin exited with code " + exitCode.ToString(System.Globalization.CultureInfo.InvariantCulture));
            }
            if (action != "data" && action != "stdout" && action != "stderr") return false;
            byte[] data = args[1] as byte[];
            if (data == null && args[1] is Dictionary<string, object>)
            {
                Dictionary<string, object> output = (Dictionary<string, object>)args[1];
                data = GetBytes(output, "chunk") ?? GetBytes(output, "content");
                if (data == null && output.ContainsKey("stdout")) data = Encoding.UTF8.GetBytes(GetString(output, "stdout"));
                if (data == null) return false;
            }
            if (data == null && args[1] is string) data = Encoding.UTF8.GetBytes((string)args[1]);
            return data != null && owner.WriteStreamData(entry, stream, data);
        }
        public override int GetHashCode() { return (int)stream.Id; }
    }

    private object FindStreamPlugin(string target, Dictionary<string, object> args)
    {
        object[] result = new object[1];
        return Call(new object[] { "_get_stream_plugin", target, args, result }) ? result[0] : null;
    }

    private bool ResetStream(MuxSession entry, uint stream, byte[] trace, string code, string message)
    {
        LogicalStream current;
        lock (entry)
        {
            if (entry.Streams.TryGetValue(stream, out current))
            {
                current.LocalClosed = true;
                current.RemoteClosed = true;
                entry.Streams.Remove(stream);
            }
        }
        if (current != null) RemoveStream(entry, current, true);
        return WriteStream(entry, ModeStreamReset, stream, trace, EncodeMapFrame(new Dictionary<string, object> { { "code", code }, { "message", message } }), FlagError);
    }

    private bool WriteStream(MuxSession entry, int mode, uint stream, byte[] trace, byte[] data, int flags)
    {
        lock (entry.SendLock)
        {
            byte[] nonce = NextNonce(entry);
            return WriteMux(entry, Pack(mode, FlagResponse | flags, stream, trace, data, nonce));
        }
    }

    private static bool WriteMux(MuxSession entry, byte[] wire)
    {
        lock (entry.SendLock)
        {
            try { return entry.Sink.Equals(new object[] { "mux_write", wire }); }
            catch { return false; }
        }
    }

    private bool CloseMux(string id)
    {
        MuxSession entry;
        lock (_sync) { if (!_sessions.TryGetValue(id, out entry)) return false; _sessions.Remove(id); }
        LogicalStream[] streams;
        lock (entry)
        {
            streams = new List<LogicalStream>(entry.Streams.Values).ToArray();
            entry.Streams.Clear();
        }
        for (int i = 0; i < streams.Length; i++) RemoveStream(entry, streams[i], true);
        lock (entry.SendLock)
        {
            try { entry.Sink.Equals(new object[] { "mux_eof" }); } catch { }
        }
        return true;
    }


    private static string GetString(Dictionary<string, object> map, string key)
    {
        if (map == null) return "";
        object value; if (!map.TryGetValue(key, out value) || value == null) return "";
        if (value is byte[]) return Encoding.UTF8.GetString((byte[])value);
        return Convert.ToString(value, System.Globalization.CultureInfo.InvariantCulture) ?? "";
    }
    private static byte[] GetBytes(Dictionary<string, object> map, string key)
    {
        if (map == null) return null;
        object value; if (!map.TryGetValue(key, out value)) return null;
        if (value is byte[]) return (byte[])value;
        if (value is string) return Encoding.UTF8.GetBytes((string)value);
        return null;
    }
    private static Dictionary<string, object> GetMap(Dictionary<string, object> map, string key)
    { object value; return map != null && map.TryGetValue(key, out value) ? value as Dictionary<string, object> : null; }
    private static long GetLong(Dictionary<string, object> map, string key, long fallback)
    { object v; if (map.TryGetValue(key, out v) && v != null) try { return Convert.ToInt64(v, System.Globalization.CultureInfo.InvariantCulture); } catch { } return fallback; }
    private static bool GetBool(Dictionary<string, object> map, string key, bool fallback)
    { object v; if (!map.TryGetValue(key, out v) || v == null) return fallback; if (v is bool) return (bool)v; return GetString(map, key) == "1" || GetString(map, key) == "true"; }
    private static uint ReadBE32(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }
    private static void WriteBE32(byte[] b, int o, uint v) { b[o] = (byte)(v >> 24); b[o + 1] = (byte)(v >> 16); b[o + 2] = (byte)(v >> 8); b[o + 3] = (byte)v; }
}
