using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
#if NET8_0_OR_GREATER
using System.Net.Http;
#endif
using System.Net.Security;
using System.Net.Sockets;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Authentication;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;
#if NET8_0_OR_GREATER
using System.Threading.Tasks;
#endif

public sealed class NoOnePlugin
{
    private const int MaxActiveTasks = 8;
    private const int MaxTerminalTasks = 100;
    private const int MaxEvents = 200;
    private const long MaxSafeInteger = 9007199254740991L;
    private const int MaxUrlBytes = 8192;
    private const int MaxPathBytes = 4096;
    private const int MaxHeaderBytes = 64 * 1024;
    private const int MaxHeaderLines = 128;
    private const int MaxResponseHeaderBytes = 128 * 1024;
    private const int MaxResponseHeaderLine = 16 * 1024;
    private const int DefaultSliceBytes = 4 * 1024 * 1024;
    private const int DefaultSliceMS = 15000;
    private const int BufferSize = 64 * 1024;
    private const int MinTimeoutMS = 500;
    private const int MaxTimeoutMS = 30000;
    private static readonly bool IsWindows = Path.DirectorySeparatorChar == '\\';

    private readonly object taskLock = new object();
    private readonly Dictionary<string, Dictionary<string, object>> tasks =
        new Dictionary<string, Dictionary<string, object>>(StringComparer.Ordinal);
    private readonly Dictionary<string, DlRuntime> runtimes =
        new Dictionary<string, DlRuntime>(StringComparer.Ordinal);
    private readonly RandomNumberGenerator rng = RandomNumberGenerator.Create();

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close")
        {
            ClosePlugin();
            return true;
        }
        if (action != "exec" || ctx.Length < 3) return false;
        Dictionary<string, object> args = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> outMap = ctx[2] as Dictionary<string, object>;
        if (args == null || outMap == null) return false;
        HandleExec(args, outMap);
        return true;
    }

    public override int GetHashCode() { return 0x48444C50; }

    private sealed class DlException : Exception
    {
        public readonly string Code;

        public DlException(string code, string message) : base(message)
        {
            Code = code;
        }
    }

    private sealed class DlRuntime
    {
        public volatile bool cancelRequested;
        public volatile bool closeRequested;
        public readonly object sync = new object();
        public DlParams parameters;
        public Dictionary<string, object> task;
        public DlDestCtx destCtx;
#if NET8_0_OR_GREATER
        public CancellationTokenSource cancelSource;
        public HttpResponseMessage response;
        public Stream responseStream;
#endif
        public TcpClient socketClient;
        public NetworkStream socketStream;
    }

    private abstract class DlBodyReader
    {
        public abstract int ReadChunk(byte[] buffer, int offset, int count, int timeoutMS, DlRuntime runtime);
        public abstract void Close();
    }

    private sealed class DlRawBodyReader : DlBodyReader
    {
        private readonly Stream stream;
        private readonly int mode;
        private long remaining;
        private bool needChunkTerminator;
        private bool done;

        public DlRawBodyReader(Stream streamValue, int modeValue, long length)
        {
            stream = streamValue;
            mode = modeValue;
            remaining = length;
        }

        public override int ReadChunk(byte[] buffer, int offset, int count, int timeoutMS, DlRuntime runtime)
        {
            if (done) return 0;
            if (runtime != null)
            {
                if (runtime.closeRequested) throw Fail("interrupted", "download interrupted by plugin unload");
                if (runtime.cancelRequested) throw Fail("canceled", "download canceled");
            }
            SetStreamTimeouts(stream, runtime, timeoutMS);
            try
            {
                if (mode == 0)
                {
                    int countRead = stream.Read(buffer, offset, count);
                    if (countRead <= 0)
                    {
                        done = true;
                        return 0;
                    }
                    return countRead;
                }
                if (mode == 1)
                {
                    if (remaining <= 0L)
                    {
                        done = true;
                        return 0;
                    }
                    int want = (int)Math.Min((long)count, remaining);
                    int countRead = stream.Read(buffer, offset, want);
                    if (countRead <= 0)
                    {
                        throw Fail("network_error", "response ended before Content-Length was satisfied");
                    }
                    remaining -= countRead;
                    if (remaining == 0L) done = true;
                    return countRead;
                }
                if (remaining == 0L)
                {
                    if (needChunkTerminator)
                    {
                        ConsumeChunkTerminator();
                        needChunkTerminator = false;
                    }
                    long chunkSize = ReadChunkSize();
                    if (chunkSize == 0L)
                    {
                        ReadChunkedTrailers();
                        done = true;
                        return 0;
                    }
                    remaining = chunkSize;
                }
                int chunkWant = (int)Math.Min((long)count, remaining);
                int chunkRead = stream.Read(buffer, offset, chunkWant);
                if (chunkRead <= 0)
                {
                    throw Fail("network_error", "connection closed while reading chunked response");
                }
                remaining -= chunkRead;
                if (remaining == 0L) needChunkTerminator = true;
                return chunkRead;
            }
            catch (DlException)
            {
                throw;
            }
            catch (Exception err)
            {
                if (runtime != null && runtime.closeRequested)
                {
                    throw Fail("interrupted", "download interrupted by plugin unload");
                }
                if (runtime != null && runtime.cancelRequested) throw Fail("canceled", "download canceled");
                if (IsTimeoutFailure(err)) throw Fail("timeout", "read timed out");
                throw Fail("network_error", ErrorMessageOf(err));
            }
        }

        private byte[] ReadLimitedLine(int maxLength)
        {
            MemoryStream line = new MemoryStream();
            while (true)
            {
                int value = stream.ReadByte();
                if (value < 0)
                {
                    if (line.Length == 0) return null;
                    throw Fail("network_error", "connection closed while reading chunked response");
                }
                if (value == '\n') break;
                line.WriteByte((byte)value);
                if (line.Length > maxLength) throw Fail("network_error", "chunk framing line exceeds limit");
            }
            byte[] raw = line.ToArray();
            int length = raw.Length;
            if (length > 0 && raw[length - 1] == '\r') length--;
            if (length > maxLength) throw Fail("network_error", "chunk framing line exceeds limit");
            byte[] trimmed = new byte[length];
            Array.Copy(raw, trimmed, length);
            return trimmed;
        }

        private long ReadChunkSize()
        {
            byte[] bytes = ReadLimitedLine(1024);
            if (bytes == null) throw Fail("network_error", "connection closed while reading chunked response");
            string line = Encoding.UTF8.GetString(bytes).Trim();
            int semicolon = line.IndexOf(';');
            if (semicolon >= 0) line = line.Substring(0, semicolon).Trim();
            if (line.Length == 0) throw Fail("network_error", "invalid chunk size");
            long value = 0L;
            for (int i = 0; i < line.Length; i++)
            {
                int digit = HexDigit(line[i]);
                if (digit < 0) throw Fail("network_error", "invalid chunk size");
                value = value * 16L + digit;
                if (value > MaxSafeInteger) throw Fail("network_error", "chunk size out of range");
            }
            return value;
        }

        private void ConsumeChunkTerminator()
        {
            int first = stream.ReadByte();
            if (first < 0) throw Fail("network_error", "connection closed after chunk data");
            if (first == '\n') return;
            if (first != '\r') throw Fail("network_error", "invalid chunk terminator");
            int second = stream.ReadByte();
            if (second != '\n') throw Fail("network_error", "invalid chunk terminator");
        }

        private void ReadChunkedTrailers()
        {
            int total = 0;
            while (true)
            {
                byte[] line = ReadLimitedLine(MaxResponseHeaderLine);
                if (line == null) throw Fail("network_error", "connection closed while reading chunked trailers");
                total += line.Length;
                if (total > MaxResponseHeaderBytes) throw Fail("network_error", "chunk trailers exceed 128 KiB");
                if (line.Length == 0) return;
            }
        }

        public override void Close()
        {
            try { stream.Close(); } catch (Exception) { }
        }
    }

#if NET8_0_OR_GREATER
    private sealed class DlHttpClientBodyReader : DlBodyReader
    {
        private readonly Stream stream;
        private readonly DlRuntime runtime;
        private bool done;

        public DlHttpClientBodyReader(Stream streamValue, DlRuntime runtimeValue)
        {
            stream = streamValue;
            runtime = runtimeValue;
        }

        public override int ReadChunk(byte[] buffer, int offset, int count, int timeoutMS, DlRuntime runtimeValue)
        {
            if (done) return 0;
            if (runtimeValue != null && runtimeValue.closeRequested)
                throw Fail("interrupted", "download interrupted by plugin unload");
            if (runtimeValue != null && runtimeValue.cancelRequested)
                throw Fail("canceled", "download canceled");
            CancellationTokenSource linked = null;
            try
            {
                if (runtimeValue != null && runtimeValue.cancelSource != null)
                {
                    linked = CancellationTokenSource.CreateLinkedTokenSource(runtimeValue.cancelSource.Token);
                }
                else
                {
                    linked = new CancellationTokenSource();
                }
                linked.CancelAfter(timeoutMS);
                int countRead = stream.ReadAsync(buffer, offset, count, linked.Token).GetAwaiter().GetResult();
                if (countRead <= 0)
                {
                    done = true;
                    return 0;
                }
                return countRead;
            }
            catch (OperationCanceledException)
            {
                if (runtimeValue != null && runtimeValue.closeRequested)
                    throw Fail("interrupted", "download interrupted by plugin unload");
                if (runtimeValue != null && runtimeValue.cancelRequested)
                    throw Fail("canceled", "download canceled");
                throw Fail("timeout", "read timed out");
            }
            catch (IOException err)
            {
                if (runtimeValue != null && runtimeValue.closeRequested)
                    throw Fail("interrupted", "download interrupted by plugin unload");
                if (runtimeValue != null && runtimeValue.cancelRequested)
                    throw Fail("canceled", "download canceled");
                if (IsTimeoutFailure(err)) throw Fail("timeout", "read timed out");
                throw Fail("network_error", ErrorMessageOf(err));
            }
            finally
            {
                if (linked != null) linked.Dispose();
            }
        }

        public override void Close()
        {
            try { stream.Close(); } catch (Exception) { }
        }
    }
#endif

    private sealed class DlRawHead
    {
        public int status;
        public List<Dictionary<string, object>> headers;
    }

    private sealed class DlResponse
    {
        public int status;
        public List<Dictionary<string, object>> headers;
        public Dictionary<string, object> meta;
        public DlBodyReader reader;
        public DlRuntime runtime;
        public Action closeAction;

        public void Close()
        {
            if (reader != null)
            {
                try { reader.Close(); } catch (Exception) { }
            }
            if (closeAction != null)
            {
                try { closeAction(); } catch (Exception) { }
            }
        }
    }

    private sealed class DlParams
    {
        public string action;
        public string taskID;
        public string url;
        public string destPath;
        public bool overwrite;
        public bool createParents;
        public bool followRedirects;
        public int maxRedirects;
        public int connectTimeoutMS;
        public int readTimeoutMS;
        public bool verifyTLS;
        public string proxyURL;
        public Uri proxyUri;
        public string proxyUsername;
        public string proxyPassword;
        public long maxBytes;
        public string expectedSHA256;
        public bool resume;
        public bool restart;
        public string resumeETag;
        public string resumeLastModified;
        public long expectedTotalBytes;
        public long sliceBytes;
        public int sliceMS;
        public bool chunked;
        public List<Dictionary<string, object>> headers;
        public string headersRaw;
        public List<string> allowedRoots;
    }

    private sealed class DlDestCtx
    {
        public string destPath;
        public string parentDir;
        public string partPath;
        public bool parentExists;
    }

    private sealed class DlResult
    {
        public bool ok;
        public string code;
        public string message;
        public Dictionary<string, object> task;
        public Dictionary<string, object> fields;
        public bool failed;
        public bool terminal;
    }

    private sealed class DlStreamContext
    {
        public DlBodyReader reader;
        public Stream output;
        public Dictionary<string, object> task;
        public DlRuntime runtime;
        public long offset;
        public long written;
        public long maxAllowed;
        public long sliceBytes;
        public bool sliceMode;
        public int readTimeoutMS;
        public long deadlineTicks;
        public long bodyLength;
        public bool bodyLengthKnown;
        public bool bodyComplete;
        public string pauseReason = "";
        public string bodyErrorCode = "";
        public string bodyErrorMessage = "";
    }

    private sealed class DlStreamResult
    {
        public long written;
        public string pauseReason = "";
        public string bodyErrorCode = "";
        public string bodyErrorMessage = "";
        public bool bodyComplete;
    }

    private static DlException Fail(string code, string message)
    {
        return new DlException(code, message == null || message.Length == 0 ? code : message);
    }

    private static void SetStreamTimeouts(Stream stream, DlRuntime runtime, int timeoutMS)
    {
        if (timeoutMS < 1) timeoutMS = 1;
        if (stream != null)
        {
            try { stream.ReadTimeout = timeoutMS; } catch (Exception) { }
            try { stream.WriteTimeout = timeoutMS; } catch (Exception) { }
        }
        if (runtime == null) return;
        if (runtime.socketStream != null)
        {
            try { runtime.socketStream.ReadTimeout = timeoutMS; } catch (Exception) { }
            try { runtime.socketStream.WriteTimeout = timeoutMS; } catch (Exception) { }
        }
        if (runtime.socketClient != null)
        {
            try { runtime.socketClient.ReceiveTimeout = timeoutMS; } catch (Exception) { }
            try { runtime.socketClient.SendTimeout = timeoutMS; } catch (Exception) { }
        }
    }

    private static string ErrorCodeOf(Exception err)
    {
        Exception current = err;
        while (current != null)
        {
            DlException dl = current as DlException;
            if (dl != null) return dl.Code;
            current = current.InnerException;
        }
        if (err is AuthenticationException) return "tls_failed";
        if (err is UnauthorizedAccessException) return "permission_denied";
        if (err is DirectoryNotFoundException || err is FileNotFoundException) return "path_not_found";
        if (err is SocketException)
        {
            SocketException se = (SocketException)err;
            return se.SocketErrorCode == SocketError.TimedOut ? "timeout" : "network_error";
        }
        if (err is IOException) return "io_error";
        return "io_error";
    }

    private static string ErrorMessageOf(Exception err)
    {
        Exception current = err;
        while (current != null)
        {
            DlException dl = current as DlException;
            if (dl != null) return dl.Message;
            current = current.InnerException;
        }
        if (err == null) return "";
        return string.IsNullOrEmpty(err.Message) ? err.GetType().Name : err.Message;
    }

    private static Dictionary<string, object> Map()
    {
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    private static List<object> ListOf()
    {
        return new List<object>();
    }

    private static string UtcNowISO()
    {
        return DateTime.UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss.fff'Z'", CultureInfo.InvariantCulture);
    }

    private static long ParseISOTicks(string value)
    {
        if (string.IsNullOrEmpty(value)) return 0L;
        try
        {
            DateTime parsed = DateTime.ParseExact(value, "yyyy-MM-dd'T'HH:mm:ss.fff'Z'",
                CultureInfo.InvariantCulture, DateTimeStyles.AdjustToUniversal | DateTimeStyles.AssumeUniversal);
            return parsed.Ticks;
        }
        catch (Exception)
        {
            return 0L;
        }
    }

    private static void PutStr(Dictionary<string, object> outMap, string key, string value)
    {
        outMap[key] = value ?? "";
    }

    private static Dictionary<string, object> EmptyResponseFields()
    {
        Dictionary<string, object> fields = Map();
        fields["ok"] = "0";
        fields["error_code"] = "";
        fields["error_message"] = "";
        fields["status"] = "";
        fields["task_id"] = "";
        fields["mode"] = "";
        fields["bytes_downloaded"] = "0";
        fields["total_bytes"] = "0";
        fields["next_offset"] = "0";
        fields["slice_completed"] = "0";
        fields["can_retry"] = "0";
        fields["resume_invalidated"] = "0";
        fields["http_status"] = "0";
        fields["final_url"] = "";
        fields["etag"] = "";
        fields["last_modified"] = "";
        fields["accept_ranges"] = "0";
        fields["content_length"] = "0";
        fields["sha256"] = "";
        fields["checksum_verified"] = "0";
        fields["state_json"] = "";
        fields["tasks_json"] = "";
        fields["headers_json"] = "[]";
        fields["redirects_json"] = "[]";
        fields["events_json"] = "[]";
        return fields;
    }

    private static void CopyFields(Dictionary<string, object> fields, Dictionary<string, object> outMap)
    {
        foreach (KeyValuePair<string, object> pair in fields)
        {
            PutStr(outMap, pair.Key, pair.Value == null ? "" : Convert.ToString(pair.Value, CultureInfo.InvariantCulture));
        }
    }

    private void HandleExec(Dictionary<string, object> args, Dictionary<string, object> outMap)
    {
        try
        {
            DlParams paramsValue = ParseParams(args, null);
            if (paramsValue.action == "probe")
            {
                CopyFields(RunProbe(paramsValue), outMap);
                return;
            }
            if (paramsValue.action == "start")
            {
                DlResult result = RunStart(paramsValue);
                Dictionary<string, object> fields = result.task == null
                    ? EmptyResponseFields() : FlatFields(result.task);
                if (result.failed)
                {
                    fields["ok"] = "0";
                    fields["error_code"] = result.code ?? "";
                    fields["error_message"] = result.message ?? result.code ?? "";
                }
                CopyFields(fields, outMap);
                return;
            }
            if (paramsValue.action == "status")
            {
                FillFlatResponse(RunStatus(paramsValue), outMap);
                return;
            }
            if (paramsValue.action == "cancel")
            {
                FillFlatResponse(RunCancel(paramsValue), outMap);
                return;
            }
            if (paramsValue.action == "list")
            {
                CopyFields(ListFields(paramsValue), outMap);
                return;
            }
            throw Fail("invalid_argument", "unsupported action: " + paramsValue.action);
        }
        catch (Exception err)
        {
            FillErrorResponse(outMap, ErrorCodeOf(err), ErrorMessageOf(err), null, null);
        }
    }

    private void ClosePlugin()
    {
        List<Dictionary<string, object>> active = new List<Dictionary<string, object>>();
        lock (taskLock)
        {
            foreach (Dictionary<string, object> task in tasks.Values)
            {
                string status = Convert.ToString(task["status"], CultureInfo.InvariantCulture);
                if (status == "queued" || status == "running" || status == "canceling") active.Add(task);
            }
        }
        foreach (Dictionary<string, object> task in active)
        {
            string now = UtcNowISO();
            lock (task)
            {
                task["status"] = "failed";
                task["error_code"] = "interrupted";
                task["error_message"] = "download interrupted by plugin unload";
                task["can_retry"] = true;
                task["finished_at"] = now;
                task["updated_at"] = now;
                task["speed_bytes_per_sec"] = 0L;
            }
            Dictionary<string, object> eventData = Map();
            eventData["error_code"] = "interrupted";
            AddEvent(task, "error", "interrupt", "download interrupted by plugin unload", eventData);
        }
        lock (taskLock)
        {
            foreach (DlRuntime runtime in runtimes.Values)
            {
                runtime.closeRequested = true;
                CloseRuntimeTransport(runtime);
            }
        }
        PruneTerminalTasks();
    }

    private static void CloseRuntimeTransport(DlRuntime runtime)
    {
        if (runtime == null) return;
        lock (runtime.sync)
        {
#if NET8_0_OR_GREATER
            if (runtime.cancelSource != null)
            {
                try { runtime.cancelSource.Cancel(); } catch (Exception) { }
            }
            if (runtime.response != null)
            {
                try { runtime.response.Dispose(); } catch (Exception) { }
                runtime.response = null;
            }
#endif
            if (runtime.socketStream != null)
            {
                try { runtime.socketStream.Close(); } catch (Exception) { }
            }
            if (runtime.socketClient != null)
            {
                try { runtime.socketClient.Close(); } catch (Exception) { }
            }
        }
    }

    private static string ArgStr(Dictionary<string, object> args, string key, string def)
    {
        if (args == null || !args.ContainsKey(key) || args[key] == null) return def;
        object value = args[key];
        if (value is byte[]) return Encoding.UTF8.GetString((byte[])value);
        if (value is string) return (string)value;
        if (value is bool) return ((bool)value) ? "1" : "0";
        if (value is IList)
        {
            StringBuilder text = new StringBuilder();
            bool first = true;
            foreach (object item in (IList)value)
            {
                if (!first) text.Append('\n');
                first = false;
                if (item is byte[]) text.Append(Encoding.UTF8.GetString((byte[])item));
                else if (item is bool) text.Append(((bool)item) ? "1" : "0");
                else if (item != null) text.Append(Convert.ToString(item, CultureInfo.InvariantCulture));
            }
            return text.ToString();
        }
        return Convert.ToString(value, CultureInfo.InvariantCulture) ?? def;
    }

    private static bool ArgPresent(Dictionary<string, object> args, string key)
    {
        if (args == null || !args.ContainsKey(key) || args[key] == null) return false;
        return ArgStr(args, key, "").Trim().Length > 0;
    }

    private static bool IsActiveStatus(string status)
    {
        return status == "queued" || status == "running" || status == "canceling";
    }

    private static bool IsTerminalStatus(string status)
    {
        return status == "completed" || status == "failed" || status == "canceled";
    }

    private static bool ArgBool(Dictionary<string, object> args, string key, bool def)
    {
        if (args == null || !args.ContainsKey(key) || args[key] == null) return def;
        string value = ArgStr(args, key, "").Trim().ToLowerInvariant();
        if (value.Length == 0) return def;
        if (value == "1" || value == "true") return true;
        if (value == "0" || value == "false") return false;
        throw Fail("invalid_argument", key + " must be a boolean");
    }

    private static long ArgLong(Dictionary<string, object> args, string key, long def, long min, long max)
    {
        if (args == null || !args.ContainsKey(key) || args[key] == null) return def;
        string value = ArgStr(args, key, "").Trim();
        if (value.Length == 0) return def;
        long number;
        if (!long.TryParse(value, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out number))
        {
            throw Fail("invalid_argument", key + " must be an integer");
        }
        if (number < min || number > max)
        {
            throw Fail("invalid_argument", key + " must be between " + min.ToString(CultureInfo.InvariantCulture)
                + " and " + max.ToString(CultureInfo.InvariantCulture));
        }
        return number;
    }

    private static int ArgInt(Dictionary<string, object> args, string key, int def, int min, int max)
    {
        return (int)ArgLong(args, key, def, min, max);
    }

    private static int Utf8Length(string value)
    {
        return value == null ? 0 : Encoding.UTF8.GetByteCount(value);
    }

    private static bool ContainsControl(string value)
    {
        if (value == null) return false;
        for (int i = 0; i < value.Length; i++)
        {
            if (char.IsControl(value[i])) return true;
        }
        return false;
    }

    private static bool IsWindowsAbsolute(string value)
    {
        if (string.IsNullOrEmpty(value)) return false;
        if ((value.StartsWith("\\\\") || value.StartsWith("//")) && value.Length > 2)
        {
            string rest = value.Substring(2).Replace('\\', '/');
            int first = rest.IndexOf('/');
            if (first <= 0) return false;
            int second = rest.IndexOf('/', first + 1);
            return second < 0 ? rest.Length > first + 1 : second > first + 1;
        }
        return value.Length >= 3 && char.IsLetter(value[0]) && value[1] == ':'
            && (value[2] == '\\' || value[2] == '/');
    }

    private static string BaseName(string raw)
    {
        string trimmed = raw ?? "";
        while (trimmed.Length > 1 && (trimmed.EndsWith("/") || trimmed.EndsWith("\\")))
        {
            trimmed = trimmed.Substring(0, trimmed.Length - 1);
        }
        int slash = trimmed.LastIndexOf('/');
        int backslash = IsWindows ? trimmed.LastIndexOf('\\') : -1;
        int idx = slash > backslash ? slash : backslash;
        return idx < 0 ? trimmed : trimmed.Substring(idx + 1);
    }

    private static void ValidateWindowsSegment(string part)
    {
        if (string.IsNullOrEmpty(part)) return;
        if (part == "." || part == "..")
        {
            throw Fail("invalid_path", "dest_path must not contain dot traversal segments");
        }
        if (part.IndexOfAny(new char[] { '<', '>', ':', '"', '|', '?', '*' }) >= 0
            || part.EndsWith(".") || part.EndsWith(" "))
        {
            throw Fail("invalid_path", "dest_path contains characters or suffixes invalid on Windows");
        }
        string stem = part;
        int dot = stem.IndexOf('.');
        if (dot >= 0) stem = stem.Substring(0, dot);
        stem = stem.Trim().ToUpperInvariant();
        if (stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL"
            || (stem.Length == 4 && (stem.StartsWith("COM") || stem.StartsWith("LPT"))
                && stem[3] >= '1' && stem[3] <= '9'))
        {
            throw Fail("invalid_path", "dest_path uses a reserved Windows filename");
        }
    }

    private static void ValidateDestPath(string raw)
    {
        if (string.IsNullOrEmpty(raw)) throw Fail("invalid_path", "dest_path is required");
        if (Utf8Length(raw) > MaxPathBytes) throw Fail("invalid_path", "dest_path exceeds 4096 bytes");
        if (ContainsControl(raw)) throw Fail("invalid_path", "dest_path contains control characters");
        if (raw.EndsWith("/") || (IsWindows && raw.EndsWith("\\"))) throw Fail("invalid_path", "dest_path must name a file");
        bool absolute = IsWindows ? IsWindowsAbsolute(raw) : raw.StartsWith("/");
        if (!absolute) throw Fail("invalid_path", "dest_path must be absolute");
        if (IsWindows)
        {
            string normalized = raw.Replace('/', '\\');
            string remainder;
            if (normalized.Length >= 3 && char.IsLetter(normalized[0]) && normalized[1] == ':' && normalized[2] == '\\')
            {
                remainder = normalized.Substring(3).TrimStart('\\');
            }
            else if (normalized.StartsWith("\\\\", StringComparison.Ordinal))
            {
                string after = normalized.Substring(2);
                int first = after.IndexOf('\\');
                if (first <= 0) throw Fail("invalid_path", "dest_path must name a file");
                string server = after.Substring(0, first);
                int second = after.IndexOf('\\', first + 1);
                if (second <= first + 1) throw Fail("invalid_path", "dest_path must name a file");
                string share = after.Substring(first + 1, second - first - 1);
                ValidateWindowsSegment(server);
                ValidateWindowsSegment(share);
                remainder = after.Substring(second + 1).TrimStart('\\');
            }
            else
            {
                throw Fail("invalid_path", "dest_path must be absolute");
            }
            if (remainder.Length == 0) throw Fail("invalid_path", "dest_path must name a file");
            string[] parts = remainder.Split(new char[] { '\\' }, StringSplitOptions.RemoveEmptyEntries);
            for (int i = 0; i < parts.Length; i++)
            {
                ValidateWindowsSegment(parts[i]);
            }
        }
        else
        {
            string[] parts = raw.Split(new char[] { '/' }, StringSplitOptions.RemoveEmptyEntries);
            for (int i = 0; i < parts.Length; i++)
            {
                string part = parts[i];
                if (part == "." || part == "..")
                {
                    throw Fail("invalid_path", "dest_path must not contain dot traversal segments");
                }
            }
        }
        string baseName = BaseName(raw);
        if (baseName.Length == 0 || baseName == "." || baseName == ".." || baseName == "/" || baseName == "\\")
        {
            throw Fail("invalid_path", "dest_path must name a file");
        }
    }

    private static void ValidateTaskID(string taskID)
    {
        if (taskID == null || !Regex.IsMatch(taskID, "^[A-Za-z0-9_-]{1,64}$"))
        {
            throw Fail("invalid_argument", "task_id must match [A-Za-z0-9_-]{1,64}");
        }
    }

    private string GenerateTaskID()
    {
        byte[] bytes = new byte[12];
        lock (rng) { rng.GetBytes(bytes); }
        return "httpdl_" + Hex(bytes);
    }

    private static string Hex(byte[] bytes)
    {
        StringBuilder text = new StringBuilder(bytes.Length * 2);
        for (int i = 0; i < bytes.Length; i++) text.Append(bytes[i].ToString("x2", CultureInfo.InvariantCulture));
        return text.ToString();
    }

    private static string NormalizeSHA256(string raw)
    {
        string value = (raw ?? "").Trim().ToLowerInvariant();
        if (value.Length == 0) return "";
        if (value.Length != 64 || !Regex.IsMatch(value, "^[0-9a-f]{64}$"))
        {
            throw Fail("invalid_argument", "expected_sha256 must contain 64 hexadecimal characters");
        }
        return value;
    }

    private static List<Dictionary<string, object>> NormalizeHeaders(string raw)
    {
        List<Dictionary<string, object>> entries = new List<Dictionary<string, object>>();
        if (string.IsNullOrEmpty(raw)) return entries;
        if (Utf8Length(raw) > MaxHeaderBytes) throw Fail("invalid_argument", "headers exceed 64 KiB");
        string normalized = raw.Replace("\r\n", "\n");
        if (normalized.IndexOf('\r') >= 0)
        {
            throw Fail("invalid_argument", "headers contain a bare carriage return");
        }
        string[] lines = normalized.Split(new char[] { '\n' });
        for (int i = 0; i < lines.Length; i++)
        {
            string line = lines[i];
            if (line.Length == 0) continue;
            if (entries.Count >= MaxHeaderLines) throw Fail("invalid_argument", "headers exceed 128 lines");
            int colon = line.IndexOf(':');
            if (colon <= 0) throw Fail("invalid_argument", "invalid header line: " + line);
            string name = line.Substring(0, colon).Trim();
            string value = line.Substring(colon + 1).Trim();
            if (!Regex.IsMatch(name, "^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$"))
            {
                throw Fail("invalid_argument", "invalid header name: " + name);
            }
            string lower = name.ToLowerInvariant();
            if (lower == "host" || lower == "range" || lower == "if-range" || lower == "accept-encoding"
                || lower == "proxy-authorization" || lower == "proxy-connection" || lower == "connection"
                || lower == "content-length" || lower == "transfer-encoding" || lower == "expect"
                || lower == "te" || lower == "upgrade")
            {
                throw Fail("invalid_argument", "header is reserved: " + name);
            }
            for (int j = 0; j < value.Length; j++)
            {
                char ch = value[j];
                if (ch == '\t') continue;
                if (ch < 32 || ch == 127) throw Fail("invalid_argument", "header contains control characters: " + name);
            }
            Dictionary<string, object> entry = Map();
            entry["name"] = name;
            entry["value"] = value;
            entries.Add(entry);
        }
        return entries;
    }

    private static List<string> ParseAllowedRoots(string raw)
    {
        List<string> roots = new List<string>();
        if (string.IsNullOrEmpty(raw)) return roots;
        string normalized = raw.Replace("\r\n", "\n");
        if (normalized.IndexOf('\r') >= 0)
        {
            throw Fail("invalid_argument", "allowed_roots contains a bare carriage return");
        }
        string[] lines = normalized.Split(new char[] { '\n' });
        for (int i = 0; i < lines.Length; i++)
        {
            string root = lines[i].Trim();
            if (root.Length == 0) continue;
            if (Utf8Length(root) > MaxPathBytes || ContainsControl(root))
            {
                throw Fail("invalid_argument", "allowed root is invalid: " + root);
            }
            bool absolute = IsWindows ? IsWindowsAbsolute(root) : root.StartsWith("/");
            if (!absolute) throw Fail("invalid_argument", "allowed root must be absolute: " + root);
            roots.Add(root);
        }
        return roots;
    }

    private static bool HasExplicitPort(string raw, Uri uri)
    {
        int schemeEnd = raw.IndexOf("://", StringComparison.Ordinal);
        if (schemeEnd < 0) return false;
        string rest = raw.Substring(schemeEnd + 3);
        int end = rest.IndexOfAny(new char[] { '/', '?', '#' });
        string authority = end < 0 ? rest : rest.Substring(0, end);
        int hostEnd = authority.LastIndexOf(']');
        if (hostEnd >= 0) return hostEnd + 1 < authority.Length && authority[hostEnd + 1] == ':';
        return authority.LastIndexOf(':') > 0;
    }

    private static Uri ValidateURL(string raw)
    {
        if (string.IsNullOrEmpty(raw)) throw Fail("invalid_argument", "url is required");
        if (Utf8Length(raw) > MaxUrlBytes) throw Fail("invalid_argument", "url exceeds 8192 bytes");
        for (int i = 0; i < raw.Length; i++)
        {
            if (char.IsControl(raw[i]) || char.IsWhiteSpace(raw[i]))
            {
                throw Fail("invalid_argument", "url contains control characters or whitespace");
            }
        }
        Uri uri;
        if (!Uri.TryCreate(raw, UriKind.Absolute, out uri))
        {
            throw Fail("invalid_argument", "invalid URL: " + raw);
        }
        string scheme = uri.Scheme.ToLowerInvariant();
        if (scheme != "http" && scheme != "https")
        {
            throw Fail("invalid_argument", "unsupported URL scheme: " + scheme);
        }
        if (string.IsNullOrEmpty(uri.Host)) throw Fail("invalid_argument", "URL host is required");
        if (!string.IsNullOrEmpty(uri.UserInfo)) throw Fail("invalid_argument", "URL userinfo is not supported");
        if (uri.Port < 1 || uri.Port > 65535) throw Fail("invalid_argument", "URL port is invalid");
        return uri;
    }

    private static Uri ValidateProxy(string raw)
    {
        if (string.IsNullOrEmpty(raw)) return null;
        if (Utf8Length(raw) > MaxUrlBytes) throw Fail("invalid_argument", "proxy_url exceeds 8192 bytes");
        for (int i = 0; i < raw.Length; i++)
        {
            if (char.IsControl(raw[i]) || char.IsWhiteSpace(raw[i]))
            {
                throw Fail("invalid_argument", "proxy_url contains control characters or whitespace");
            }
        }
        Uri uri;
        if (!Uri.TryCreate(raw, UriKind.Absolute, out uri))
        {
            throw Fail("invalid_argument", "invalid proxy_url: " + raw);
        }
        if (uri.Scheme.ToLowerInvariant() != "http") throw Fail("invalid_argument", "proxy_url must use http://");
        if (string.IsNullOrEmpty(uri.Host)) throw Fail("invalid_argument", "proxy_url host is required");
        if (!string.IsNullOrEmpty(uri.UserInfo))
        {
            throw Fail("invalid_argument", "proxy_url userinfo is not supported; use proxy_username and proxy_password");
        }
        if ((uri.AbsolutePath.Length > 0 && uri.AbsolutePath != "/") || !string.IsNullOrEmpty(uri.Query)
            || !string.IsNullOrEmpty(uri.Fragment))
        {
            throw Fail("invalid_argument", "proxy_url must not contain a path, query, or fragment");
        }
        if (!HasExplicitPort(raw, uri)) throw Fail("invalid_argument", "proxy_url requires an explicit port");
        return uri;
    }

    private static DlParams ParseParams(Dictionary<string, object> args, string actionOverride)
    {
        DlParams paramsValue = new DlParams();
        string action = actionOverride == null ? ArgStr(args, "action", "start") : actionOverride;
        action = action.Trim().ToLowerInvariant();
        if (action.Length == 0) action = "start";
        if (action != "start" && action != "probe" && action != "status"
            && action != "cancel" && action != "list")
        {
            throw Fail("invalid_argument", "unsupported action: " + action);
        }
        paramsValue.action = action;
        paramsValue.taskID = ArgStr(args, "task_id", "").Trim();
        paramsValue.url = ArgStr(args, "url", "");
        paramsValue.destPath = ArgStr(args, "dest_path", "");
        paramsValue.overwrite = ArgBool(args, "overwrite", false);
        paramsValue.createParents = ArgBool(args, "create_parents", false);
        paramsValue.followRedirects = ArgBool(args, "follow_redirects", true);
        paramsValue.maxRedirects = ArgInt(args, "max_redirects", 5, 0, 10);
        paramsValue.connectTimeoutMS = ArgInt(args, "connect_timeout_ms", 10000, MinTimeoutMS, MaxTimeoutMS);
        paramsValue.readTimeoutMS = ArgInt(args, "read_timeout_ms", 30000, MinTimeoutMS, MaxTimeoutMS);
        paramsValue.verifyTLS = ArgBool(args, "verify_tls", true);
        paramsValue.proxyURL = ArgStr(args, "proxy_url", "").Trim();
        paramsValue.proxyUsername = ArgStr(args, "proxy_username", "");
        paramsValue.proxyPassword = ArgStr(args, "proxy_password", "");
        paramsValue.maxBytes = ArgLong(args, "max_bytes", 0L, 0L, MaxSafeInteger);
        paramsValue.expectedSHA256 = NormalizeSHA256(ArgStr(args, "expected_sha256", ""));
        paramsValue.resume = ArgBool(args, "resume", false);
        paramsValue.restart = ArgBool(args, "restart", false);
        paramsValue.resumeETag = ArgStr(args, "resume_etag", "");
        paramsValue.resumeLastModified = ArgStr(args, "resume_last_modified", "");
        paramsValue.expectedTotalBytes = ArgLong(args, "expected_total_bytes", 0L, 0L, MaxSafeInteger);
        paramsValue.sliceBytes = ArgLong(args, "slice_bytes", DefaultSliceBytes, 1L, 64L * 1024L * 1024L);
        paramsValue.sliceMS = ArgInt(args, "slice_ms", DefaultSliceMS, 1, MaxTimeoutMS);
        paramsValue.chunked = ArgPresent(args, "slice_bytes") || ArgPresent(args, "slice_ms");
        paramsValue.headersRaw = ArgStr(args, "headers", "");
        paramsValue.headers = CopyHeaderList(NormalizeHeaders(paramsValue.headersRaw));
        paramsValue.allowedRoots = ParseAllowedRoots(ArgStr(args, "allowed_roots", ""));

        if (paramsValue.resume && paramsValue.restart)
        {
            throw Fail("invalid_argument", "resume and restart cannot both be enabled");
        }
        if (paramsValue.taskID.Length > 0) ValidateTaskID(paramsValue.taskID);
        if (action == "status" || action == "cancel")
        {
            if (paramsValue.taskID.Length == 0) throw Fail("invalid_argument", "task_id is required");
            ValidateDestPath(paramsValue.destPath);
        }
        if (action == "start" || action == "probe")
        {
            ValidateURL(paramsValue.url);
            paramsValue.proxyUri = ValidateProxy(paramsValue.proxyURL);
            if (paramsValue.proxyUsername.IndexOf('\r') >= 0 || paramsValue.proxyUsername.IndexOf('\n') >= 0
                || paramsValue.proxyPassword.IndexOf('\r') >= 0 || paramsValue.proxyPassword.IndexOf('\n') >= 0)
            {
                throw Fail("invalid_argument", "proxy credentials contain CR or LF");
            }
        }
        if (action == "start") ValidateDestPath(paramsValue.destPath);
        if ((action == "start" || action == "status" || action == "cancel") && paramsValue.allowedRoots.Count > 0)
        {
            string destCanonical = CanonicalAllowMissing(paramsValue.destPath);
            List<string> canonicalRoots = new List<string>();
            for (int i = 0; i < paramsValue.allowedRoots.Count; i++)
            {
                canonicalRoots.Add(CanonicalAllowMissing(paramsValue.allowedRoots[i]));
            }
            if (!WithinAnyRoot(destCanonical, canonicalRoots))
            {
                throw Fail("path_outside_allowed_roots", "destination path is outside allowed_roots");
            }
        }
        return paramsValue;
    }

    private static List<Dictionary<string, object>> CopyHeaderList(List<Dictionary<string, object>> source)
    {
        List<Dictionary<string, object>> copy = new List<Dictionary<string, object>>();
        if (source == null) return copy;
        for (int i = 0; i < source.Count; i++)
        {
            Dictionary<string, object> entry = Map();
            entry["name"] = Convert.ToString(source[i]["name"], CultureInfo.InvariantCulture) ?? "";
            entry["value"] = Convert.ToString(source[i]["value"], CultureInfo.InvariantCulture) ?? "";
            copy.Add(entry);
        }
        return copy;
    }

    private static string PlatformBaseName(string path)
    {
        string trimmed = path ?? "";
        while (trimmed.Length > 1 && (trimmed.EndsWith("/") || trimmed.EndsWith("\\")))
        {
            trimmed = trimmed.Substring(0, trimmed.Length - 1);
        }
        return Path.GetFileName(trimmed);
    }

    private static string GetFullPathSafe(string target, string code)
    {
        try
        {
            return Path.GetFullPath(target);
        }
        catch (ArgumentException err)
        {
            throw Fail(code, err.Message);
        }
        catch (NotSupportedException err)
        {
            throw Fail(code, err.Message);
        }
        catch (PathTooLongException err)
        {
            throw Fail(code, err.Message);
        }
    }

    [DllImport("libc", EntryPoint = "realpath", CallingConvention = CallingConvention.Cdecl, SetLastError = true)]
    private static extern IntPtr NativeRealpath(string path, IntPtr resolved);

    [DllImport("libc", EntryPoint = "readlink", CallingConvention = CallingConvention.Cdecl, SetLastError = true)]
    private static extern IntPtr NativeReadlink(string path, byte[] buffer, IntPtr bufferSize);

    private static bool ReadlinkIsSymlink(string path)
    {
        if (IsWindows || string.IsNullOrEmpty(path)) return false;
        try
        {
            byte[] buffer = new byte[4096];
            long result = NativeReadlink(path, buffer, new IntPtr(buffer.Length)).ToInt64();
            return result >= 0L;
        }
        catch (Exception)
        {
            return false;
        }
    }

    private static string PtrToStringUtf8(IntPtr ptr)
    {
        if (ptr == IntPtr.Zero) return "";
        int length = 0;
        while (length < 32767 && Marshal.ReadByte(ptr, length) != 0) length++;
        if (length == 0) return "";
        byte[] bytes = new byte[length];
        Marshal.Copy(ptr, bytes, 0, length);
        return Encoding.UTF8.GetString(bytes);
    }

    private static string RealPath(string target)
    {
        if (IsWindows) return GetFullPathSafe(target, "invalid_path");
        IntPtr buffer = IntPtr.Zero;
        try
        {
            buffer = Marshal.AllocHGlobal(32768);
            IntPtr result = NativeRealpath(target, buffer);
            if (result == IntPtr.Zero) return "";
            return PtrToStringUtf8(result);
        }
        catch (Exception)
        {
            return "";
        }
        finally
        {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
        }
    }

    private static bool PathExistsNoFollow(string path)
    {
        if (File.Exists(path) || Directory.Exists(path)) return true;
        if (ReadlinkIsSymlink(path)) return true;
#if NET8_0_OR_GREATER
        try
        {
            if (new FileInfo(path).LinkTarget != null) return true;
            if (new DirectoryInfo(path).LinkTarget != null) return true;
        }
        catch (Exception)
        {
        }
#else
        try
        {
            File.GetAttributes(path);
            return true;
        }
        catch (Exception)
        {
        }
#endif
        return false;
    }

    private static bool IsSymbolicLink(string path)
    {
        if (ReadlinkIsSymlink(path)) return true;
#if NET8_0_OR_GREATER
        try
        {
            FileSystemInfo info = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
            if (info.LinkTarget != null) return true;
            if (info.Exists && (info.Attributes & FileAttributes.ReparsePoint) != 0) return true;
        }
        catch (Exception)
        {
        }
#else
        try
        {
            FileAttributes attributes = File.GetAttributes(path);
            if ((attributes & FileAttributes.ReparsePoint) != 0) return true;
        }
        catch (Exception)
        {
        }
#endif
        if (!PathExistsNoFollow(path) || IsWindows) return false;
        string parent = Path.GetDirectoryName(path);
        if (string.IsNullOrEmpty(parent)) return false;
        string resolvedParent = RealPath(parent);
        string resolvedPath = RealPath(path);
        if (resolvedParent.Length == 0 || resolvedPath.Length == 0) return false;
        string expected = Path.Combine(resolvedParent, Path.GetFileName(path));
        return !string.Equals(ComparablePath(expected), ComparablePath(resolvedPath), StringComparison.Ordinal);
    }

    private static string CanonicalAllowMissing(string target)
    {
        string full = GetFullPathSafe(target, "invalid_path");
        if (IsWindows)
        {
            string cursor = full;
            while (!string.IsNullOrEmpty(cursor))
            {
                if (PathExistsNoFollow(cursor) && IsSymbolicLink(cursor))
                {
                    throw Fail("invalid_path", "path contains a reparse point: " + cursor);
                }
                string parent = Path.GetDirectoryName(cursor);
                if (string.IsNullOrEmpty(parent) || parent == cursor) break;
                cursor = parent;
            }
            return full;
        }
        List<string> tail = new List<string>();
        string current = full;
        for (int i = 0; i < 256; i++)
        {
            if (PathExistsNoFollow(current))
            {
                string real = RealPath(current);
                if (real.Length > 0)
                {
                    for (int j = tail.Count - 1; j >= 0; j--)
                    {
                        real = Path.Combine(real, tail[j]);
                    }
                    return GetFullPathSafe(real, "invalid_path");
                }
                return current;
            }
            string parent = Path.GetDirectoryName(current);
            if (string.IsNullOrEmpty(parent) || parent == current) break;
            string name = Path.GetFileName(current);
            if (!string.IsNullOrEmpty(name)) tail.Add(name);
            current = parent;
        }
        return full;
    }

    private static string ComparablePath(string value)
    {
        string normalized = IsWindows ? (value ?? "").Replace('\\', '/') : (value ?? "");
        while (normalized.Length > 1 && normalized.EndsWith("/")) normalized = normalized.Substring(0, normalized.Length - 1);
        if (IsWindows)
        {
            normalized = normalized.ToLowerInvariant();
            if (normalized.Length == 2 && normalized[1] == ':') normalized += "/";
        }
        return normalized;
    }

    private static bool WithinRoot(string candidate, string root)
    {
        string child = ComparablePath(candidate);
        string parent = ComparablePath(root);
        if (child.Length == 0 || parent.Length == 0) return false;
        if (child == parent) return true;
        string prefix = parent.EndsWith("/") ? parent : parent + "/";
        return child.StartsWith(prefix, StringComparison.Ordinal);
    }

    private static bool WithinAnyRoot(string candidate, List<string> roots)
    {
        if (roots == null) return false;
        for (int i = 0; i < roots.Count; i++)
        {
            if (WithinRoot(candidate, roots[i])) return true;
        }
        return false;
    }

    private static string PartPath(string destPath, string taskID)
    {
        string parent = Path.GetDirectoryName(destPath);
        string name = ".httpdl-" + taskID + ".part";
        return string.IsNullOrEmpty(parent) ? name : Path.Combine(parent, name);
    }

    private static DlDestCtx DestinationContext(DlParams paramsValue, bool forStart)
    {
        string destRaw = paramsValue.destPath;
        string taskID = paramsValue.taskID;
        List<string> canonicalRoots = new List<string>();
        if (paramsValue.allowedRoots != null)
        {
            for (int i = 0; i < paramsValue.allowedRoots.Count; i++)
            {
                canonicalRoots.Add(CanonicalAllowMissing(paramsValue.allowedRoots[i]));
            }
        }
        string literalPath = GetFullPathSafe(destRaw, "invalid_path");
        if (canonicalRoots.Count > 0 && !WithinAnyRoot(CanonicalAllowMissing(literalPath), canonicalRoots))
        {
            throw Fail("path_outside_allowed_roots", "destination path is outside allowed_roots");
        }
        string baseName = PlatformBaseName(literalPath);
        string parentLiteral = Path.GetDirectoryName(literalPath);
        if (string.IsNullOrEmpty(baseName) || string.IsNullOrEmpty(parentLiteral))
        {
            throw Fail("invalid_path", "destination parent is invalid");
        }
        if (!Directory.Exists(parentLiteral))
        {
            if (PathExistsNoFollow(parentLiteral))
            {
                throw Fail("invalid_path", "destination parent is not a directory");
            }
            if (!forStart || !paramsValue.createParents)
            {
                if (forStart) throw Fail("path_not_found", "destination parent does not exist");
                string missingParent = CanonicalAllowMissing(parentLiteral);
                string missingDest = Path.Combine(missingParent, baseName);
                DlDestCtx missing = new DlDestCtx();
                missing.destPath = missingDest;
                missing.parentDir = missingParent;
                missing.partPath = PartPath(missingDest, taskID);
                missing.parentExists = false;
                return missing;
            }
            try
            {
                Directory.CreateDirectory(parentLiteral);
            }
            catch (UnauthorizedAccessException err)
            {
                throw Fail("permission_denied", err.Message);
            }
            catch (IOException err)
            {
                throw Fail("io_error", err.Message);
            }
        }
        if (!Directory.Exists(parentLiteral))
        {
            throw Fail("invalid_path", "destination parent is not a directory");
        }
        string parentCanonical = CanonicalAllowMissing(parentLiteral);
        if (canonicalRoots.Count > 0 && !WithinAnyRoot(parentCanonical, canonicalRoots))
        {
            throw Fail("path_outside_allowed_roots", "destination parent is outside allowed_roots");
        }
        string effectiveDest = Path.Combine(parentCanonical, baseName);
        if (canonicalRoots.Count > 0 && !WithinAnyRoot(effectiveDest, canonicalRoots))
        {
            throw Fail("path_outside_allowed_roots", "resolved destination path is outside allowed_roots");
        }
        if (forStart && PathExistsNoFollow(effectiveDest))
        {
            if (IsSymbolicLink(effectiveDest)) throw Fail("invalid_path", "destination path is a symbolic link");
            if (!File.Exists(effectiveDest)) throw Fail("invalid_path", "destination path is not a regular file");
            if (!paramsValue.overwrite)
            {
                throw Fail("already_exists", "destination file already exists: " + effectiveDest);
            }
        }
        string part = PartPath(effectiveDest, taskID);
        if (PathExistsNoFollow(part))
        {
            if (IsSymbolicLink(part)) throw Fail("invalid_path", "part path is a symbolic link");
            if (!File.Exists(part)) throw Fail("invalid_path", "part path is not a regular file");
            if (canonicalRoots.Count > 0 && !WithinAnyRoot(CanonicalAllowMissing(part), canonicalRoots))
            {
                throw Fail("path_outside_allowed_roots", "part path is outside allowed_roots");
            }
        }
        DlDestCtx ctx = new DlDestCtx();
        ctx.destPath = effectiveDest;
        ctx.parentDir = parentCanonical;
        ctx.partPath = part;
        ctx.parentExists = true;
        return ctx;
    }

    private static string JsonEscape(string value)
    {
        if (value == null) return "\"\"";
        StringBuilder output = new StringBuilder(value.Length + 16);
        output.Append('"');
        for (int i = 0; i < value.Length; i++)
        {
            char ch = value[i];
            if (ch == '"') output.Append("\\\"");
            else if (ch == '\\') output.Append("\\\\");
            else if (ch == '\b') output.Append("\\b");
            else if (ch == '\f') output.Append("\\f");
            else if (ch == '\n') output.Append("\\n");
            else if (ch == '\r') output.Append("\\r");
            else if (ch == '\t') output.Append("\\t");
            else if (ch < 32 || (ch >= 127 && ch <= 159))
            {
                output.Append("\\u");
                output.Append(((int)ch).ToString("x4", CultureInfo.InvariantCulture));
            }
            else
            {
                output.Append(ch);
            }
        }
        output.Append('"');
        return output.ToString();
    }

    private static void AppendJson(StringBuilder output, object value)
    {
        if (value == null)
        {
            output.Append("null");
            return;
        }
        string text = value as string;
        if (text != null)
        {
            output.Append(JsonEscape(text));
            return;
        }
        if (value is bool)
        {
            output.Append(((bool)value) ? "true" : "false");
            return;
        }
        if (value is int || value is long || value is short || value is byte
            || value is uint || value is ulong || value is ushort || value is sbyte)
        {
            output.Append(Convert.ToString(value, CultureInfo.InvariantCulture));
            return;
        }
        IDictionary map = value as IDictionary;
        if (map != null)
        {
            output.Append('{');
            bool first = true;
            foreach (DictionaryEntry entry in map)
            {
                if (!first) output.Append(',');
                first = false;
                output.Append(JsonEscape(Convert.ToString(entry.Key, CultureInfo.InvariantCulture) ?? ""));
                output.Append(':');
                AppendJson(output, entry.Value);
            }
            output.Append('}');
            return;
        }
        IEnumerable list = value as IEnumerable;
        if (list != null)
        {
            output.Append('[');
            bool first = true;
            foreach (object item in list)
            {
                if (!first) output.Append(',');
                first = false;
                AppendJson(output, item);
            }
            output.Append(']');
            return;
        }
        output.Append(JsonEscape(Convert.ToString(value, CultureInfo.InvariantCulture) ?? ""));
    }

    private static string ToJSON(object value)
    {
        StringBuilder output = new StringBuilder();
        AppendJson(output, value);
        return output.ToString();
    }

    private static Dictionary<string, object> RequestSnapshot(DlParams paramsValue, string taskID)
    {
        Dictionary<string, object> request = Map();
        request["action"] = "start";
        request["task_id"] = taskID;
        request["url"] = paramsValue.url;
        request["dest_path"] = paramsValue.destPath;
        request["overwrite"] = paramsValue.overwrite;
        request["create_parents"] = paramsValue.createParents;
        request["headers"] = CopyHeaderList(paramsValue.headers);
        request["follow_redirects"] = paramsValue.followRedirects;
        request["max_redirects"] = paramsValue.maxRedirects;
        request["connect_timeout_ms"] = paramsValue.connectTimeoutMS;
        request["read_timeout_ms"] = paramsValue.readTimeoutMS;
        request["verify_tls"] = paramsValue.verifyTLS;
        request["proxy_url"] = paramsValue.proxyURL;
        request["proxy_username"] = paramsValue.proxyUsername;
        request["proxy_password"] = paramsValue.proxyPassword;
        request["max_bytes"] = paramsValue.maxBytes;
        request["expected_sha256"] = paramsValue.expectedSHA256;
        request["resume"] = paramsValue.resume;
        request["restart"] = paramsValue.restart;
        request["resume_etag"] = paramsValue.resumeETag;
        request["resume_last_modified"] = paramsValue.resumeLastModified;
        request["expected_total_bytes"] = paramsValue.expectedTotalBytes;
        request["slice_bytes"] = paramsValue.sliceBytes;
        request["slice_ms"] = paramsValue.sliceMS;
        request["allowed_roots"] = new List<string>(paramsValue.allowedRoots);
        return request;
    }

    private static Dictionary<string, object> NewTask(DlParams paramsValue, string mode, string taskID)
    {
        string now = UtcNowISO();
        Dictionary<string, object> task = Map();
        task["id"] = taskID;
        task["status"] = "queued";
        task["mode"] = mode;
        task["request"] = RequestSnapshot(paramsValue, taskID);
        task["part_path"] = PartPath(paramsValue.destPath, taskID);
        task["bytes_downloaded"] = 0L;
        task["total_bytes"] = paramsValue.expectedTotalBytes;
        task["total_bytes_known"] = paramsValue.expectedTotalBytes > 0L;
        task["next_offset"] = 0L;
        task["slice_completed"] = false;
        task["can_retry"] = false;
        task["resume_invalidated"] = false;
        task["http_status"] = 0;
        task["final_url"] = "";
        task["response_headers"] = new List<Dictionary<string, object>>();
        task["redirects"] = new List<Dictionary<string, object>>();
        task["accept_ranges"] = false;
        task["etag"] = "";
        task["last_modified"] = "";
        task["sha256"] = "";
        task["checksum_verified"] = false;
        task["error_code"] = "";
        task["error_message"] = "";
        task["events"] = new List<object>();
        task["speed_bytes_per_sec"] = 0L;
        task["created_at"] = now;
        task["started_at"] = "";
        task["finished_at"] = "";
        task["updated_at"] = now;
        task["retry_count"] = 0;
        return task;
    }

    private static Dictionary<string, object> MakeEvent(string level, string kind, string message,
        Dictionary<string, object> data)
    {
        Dictionary<string, object> item = Map();
        item["timestamp"] = UtcNowISO();
        item["level"] = level;
        item["kind"] = kind;
        item["message"] = message ?? "";
        if (data != null && data.Count > 0) item["data"] = data;
        return item;
    }

    private static void AddEvent(Dictionary<string, object> task, string level, string kind, string message,
        Dictionary<string, object> data)
    {
        lock (task)
        {
            List<object> events = task["events"] as List<object>;
            if (events == null)
            {
                events = new List<object>();
                task["events"] = events;
            }
            events.Add(MakeEvent(level, kind, message, data));
            while (events.Count > MaxEvents) events.RemoveAt(0);
        }
    }

    private static bool IsRedirectStatus(int status)
    {
        return status == 301 || status == 302 || status == 303 || status == 307 || status == 308;
    }

    private int ActiveTaskCount()
    {
        int count = 0;
        lock (taskLock)
        {
            foreach (Dictionary<string, object> task in tasks.Values)
            {
                lock (task)
                {
                    if (IsActiveStatus(Convert.ToString(task["status"], CultureInfo.InvariantCulture) ?? "")) count++;
                }
            }
        }
        return count;
    }

    private void PruneTerminalTasks()
    {
        lock (taskLock)
        {
            List<string> terminal = new List<string>();
            foreach (KeyValuePair<string, Dictionary<string, object>> entry in tasks)
            {
                lock (entry.Value)
                {
                    string status = Convert.ToString(entry.Value["status"], CultureInfo.InvariantCulture) ?? "";
                    if (IsTerminalStatus(status)) terminal.Add(entry.Key);
                }
            }
            while (terminal.Count > MaxTerminalTasks)
            {
                int oldestIndex = 0;
                long oldestTime = long.MaxValue;
                for (int i = 0; i < terminal.Count; i++)
                {
                    Dictionary<string, object> task = tasks[terminal[i]];
                    long stamp = ParseISOTicks(Convert.ToString(task["updated_at"], CultureInfo.InvariantCulture) ?? "");
                    if (stamp < oldestTime)
                    {
                        oldestTime = stamp;
                        oldestIndex = i;
                    }
                }
                tasks.Remove(terminal[oldestIndex]);
                terminal.RemoveAt(oldestIndex);
            }
        }
    }

    private static string NumField(Dictionary<string, object> source, string key, string def)
    {
        object value;
        if (!source.TryGetValue(key, out value) || value == null) return def;
        string text = Convert.ToString(value, CultureInfo.InvariantCulture);
        return string.IsNullOrEmpty(text) ? def : text;
    }

    private static string StringField(Dictionary<string, object> source, string key)
    {
        object value;
        if (!source.TryGetValue(key, out value) || value == null) return "";
        return Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
    }

    private static string FlagField(Dictionary<string, object> source, string key)
    {
        object value;
        if (!source.TryGetValue(key, out value) || value == null) return "0";
        if (value is bool) return ((bool)value) ? "1" : "0";
        string text = Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
        return text == "1" || text.Equals("true", StringComparison.OrdinalIgnoreCase) ? "1" : "0";
    }

    private static Dictionary<string, object> FlatFields(Dictionary<string, object> task)
    {
        lock (task)
        {
            Dictionary<string, object> fields = Map();
            object headers = task.ContainsKey("response_headers") ? task["response_headers"] : null;
            object redirects = task.ContainsKey("redirects") ? task["redirects"] : null;
            object events = task.ContainsKey("events") ? task["events"] : null;
            if (headers == null) headers = new List<Dictionary<string, object>>();
            if (redirects == null) redirects = new List<Dictionary<string, object>>();
            if (events == null) events = new List<object>();
            fields["ok"] = "1";
            fields["error_code"] = StringField(task, "error_code");
            fields["error_message"] = StringField(task, "error_message");
            fields["status"] = StringField(task, "status");
            fields["task_id"] = StringField(task, "id");
            fields["mode"] = StringField(task, "mode");
            fields["bytes_downloaded"] = NumField(task, "bytes_downloaded", "0");
            fields["total_bytes"] = NumField(task, "total_bytes", "0");
            fields["next_offset"] = NumField(task, "next_offset", "0");
            fields["slice_completed"] = FlagField(task, "slice_completed");
            fields["can_retry"] = FlagField(task, "can_retry");
            fields["resume_invalidated"] = FlagField(task, "resume_invalidated");
            fields["http_status"] = NumField(task, "http_status", "0");
            fields["final_url"] = StringField(task, "final_url");
            fields["etag"] = StringField(task, "etag");
            fields["last_modified"] = StringField(task, "last_modified");
            fields["accept_ranges"] = FlagField(task, "accept_ranges");
            fields["content_length"] = NumField(task, "total_bytes", "0");
            fields["sha256"] = StringField(task, "sha256");
            fields["checksum_verified"] = FlagField(task, "checksum_verified");
            fields["state_json"] = ToJSON(task);
            fields["tasks_json"] = "";
            fields["headers_json"] = ToJSON(headers);
            fields["redirects_json"] = ToJSON(redirects);
            fields["events_json"] = ToJSON(events);
            return fields;
        }
    }

    private static void FillFlatResponse(Dictionary<string, object> task, Dictionary<string, object> outMap)
    {
        CopyFields(FlatFields(task), outMap);
    }

    private static void FillErrorResponse(Dictionary<string, object> outMap, string code, string message,
        Dictionary<string, object> task, Dictionary<string, object> extra)
    {
        Dictionary<string, object> fields = task == null ? EmptyResponseFields() : FlatFields(task);
        fields["ok"] = "0";
        fields["error_code"] = code ?? "";
        fields["error_message"] = message ?? code ?? "";
        if (extra != null)
        {
            foreach (KeyValuePair<string, object> pair in extra)
            {
                fields[pair.Key] = Convert.ToString(pair.Value, CultureInfo.InvariantCulture) ?? "";
            }
        }
        CopyFields(fields, outMap);
    }

    private Dictionary<string, object> ListFields(DlParams paramsValue)
    {
        List<string> canonicalRoots = new List<string>();
        if (paramsValue != null && paramsValue.allowedRoots != null)
        {
            for (int i = 0; i < paramsValue.allowedRoots.Count; i++)
            {
                canonicalRoots.Add(CanonicalAllowMissing(paramsValue.allowedRoots[i]));
            }
        }
        List<object> all = new List<object>();
        int active = 0;
        int queued = 0;
        int running = 0;
        int completed = 0;
        int failed = 0;
        int canceled = 0;
        int canceling = 0;
        int interrupted = 0;
        lock (taskLock)
        {
            foreach (Dictionary<string, object> task in tasks.Values)
            {
                Dictionary<string, object> summary = Map();
                string status;
                string errorCode;
                string destPath = "";
                lock (task)
                {
                    foreach (KeyValuePair<string, object> pair in task) summary[pair.Key] = pair.Value;
                    status = StringField(task, "status");
                    errorCode = StringField(task, "error_code");
                    Dictionary<string, object> request = task["request"] as Dictionary<string, object>;
                    if (request != null) destPath = StringField(request, "dest_path");
                }
                if (canonicalRoots.Count > 0 && destPath.Length > 0)
                {
                    if (!WithinAnyRoot(CanonicalAllowMissing(destPath), canonicalRoots)) continue;
                }
                summary["response_headers"] = new List<Dictionary<string, object>>();
                summary["redirects"] = new List<Dictionary<string, object>>();
                summary["events"] = new List<object>();
                all.Add(summary);
                if (IsActiveStatus(status)) active++;
                if (status == "queued") queued++;
                else if (status == "running") running++;
                else if (status == "completed") completed++;
                else if (status == "failed") failed++;
                else if (status == "canceled") canceled++;
                else if (status == "canceling") canceling++;
                if (status == "failed" && errorCode == "interrupted") interrupted++;
            }
        }
        Dictionary<string, object> summaryMap = Map();
        summaryMap["total"] = all.Count;
        summaryMap["active"] = active;
        summaryMap["queued"] = queued;
        summaryMap["running"] = running;
        summaryMap["completed"] = completed;
        summaryMap["failed"] = failed;
        summaryMap["canceled"] = canceled;
        summaryMap["canceling"] = canceling;
        summaryMap["interrupted"] = interrupted;
        Dictionary<string, object> state = Map();
        state["tasks"] = all;
        state["summary"] = summaryMap;
        Dictionary<string, object> fields = EmptyResponseFields();
        fields["ok"] = "1";
        fields["error_code"] = "";
        fields["error_message"] = "";
        fields["tasks_json"] = ToJSON(all);
        fields["state_json"] = ToJSON(state);
        return fields;
    }

    private Dictionary<string, object> TaskById(string taskID)
    {
        lock (taskLock)
        {
            Dictionary<string, object> task;
            return tasks.TryGetValue(taskID, out task) ? task : null;
        }
    }

    private DlRuntime GetRuntime(string taskID)
    {
        lock (taskLock)
        {
            DlRuntime runtime;
            return runtimes.TryGetValue(taskID, out runtime) ? runtime : null;
        }
    }

    private void RemoveRuntime(string taskID, DlRuntime runtime)
    {
        lock (taskLock)
        {
            DlRuntime current;
            if (runtimes.TryGetValue(taskID, out current) && object.ReferenceEquals(current, runtime))
            {
                runtimes.Remove(taskID);
            }
        }
    }

    private static string TaskStatus(Dictionary<string, object> task)
    {
        lock (task)
        {
            return StringField(task, "status");
        }
    }

    private Dictionary<string, object> RunStatus(DlParams paramsValue)
    {
        if (paramsValue.chunked) return ChunkedStatus(paramsValue);
        string taskID = paramsValue.taskID;
        Dictionary<string, object> task = TaskById(taskID);
        if (task == null) throw Fail("task_not_found", "task not found: " + taskID);
        lock (task)
        {
            task["speed_bytes_per_sec"] = 0L;
            string started = StringField(task, "started_at");
            long bytes = ParseLongValue(task["bytes_downloaded"]);
            if (StringField(task, "status") == "running" && started.Length > 0 && bytes > 0L)
            {
                long elapsed = Math.Max(1L,
                    (DateTime.UtcNow.Ticks - ParseISOTicks(started)) / TimeSpan.TicksPerMillisecond);
                task["speed_bytes_per_sec"] = bytes * 1000L / elapsed;
            }
        }
        return task;
    }

    private static long ParseLongValue(object value)
    {
        if (value == null) return 0L;
        if (value is long) return (long)value;
        long parsed;
        return long.TryParse(Convert.ToString(value, CultureInfo.InvariantCulture),
            NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out parsed) ? parsed : 0L;
    }

    private static Dictionary<string, object> ChunkedStatus(DlParams paramsValue)
    {
        DlDestCtx destCtx = DestinationContext(paramsValue, false);
        bool partExists = false;
        long bytes = 0L;
        if (PathExistsNoFollow(destCtx.partPath))
        {
            if (IsSymbolicLink(destCtx.partPath)) throw Fail("invalid_path", "part path is a symbolic link");
            if (!File.Exists(destCtx.partPath)) throw Fail("invalid_path", "part path is not a regular file");
            FileInfo info = new FileInfo(destCtx.partPath);
            bytes = info.Length;
            partExists = true;
        }
        Dictionary<string, object> state = NewTask(paramsValue, "chunked", paramsValue.taskID);
        lock (state)
        {
            state["status"] = partExists ? "running" : "queued";
            state["bytes_downloaded"] = bytes;
            state["next_offset"] = bytes;
            state["total_bytes"] = paramsValue.expectedTotalBytes;
            state["total_bytes_known"] = paramsValue.expectedTotalBytes > 0L;
            state["part_exists"] = partExists;
            state["updated_at"] = UtcNowISO();
        }
        return state;
    }

    private void SetError(Dictionary<string, object> task, string code, string message)
    {
        string text = string.IsNullOrEmpty(message) ? code : message;
        string now = UtcNowISO();
        lock (task)
        {
            task["status"] = code == "canceled" ? "canceled" : "failed";
            task["error_code"] = code;
            task["error_message"] = text;
            task["finished_at"] = now;
            task["updated_at"] = now;
            task["speed_bytes_per_sec"] = 0L;
            task["can_retry"] = code == "canceled" || code == "interrupted" || code == "max_bytes_exceeded"
                || code == "checksum_mismatch" || code == "network_error" || code == "timeout"
                || code == "tls_failed" || code == "proxy_connect_failed" || code == "resume_invalidated";
            task["resume_invalidated"] = code == "resume_invalidated";
        }
        Dictionary<string, object> eventData = Map();
        eventData["error_code"] = code;
        AddEvent(task, "error", "error", text, eventData);
        PruneTerminalTasks();
    }

    private static void UnlinkPart(DlDestCtx destCtx)
    {
        if (!PathExistsNoFollow(destCtx.partPath)) return;
        if (IsSymbolicLink(destCtx.partPath) || !File.Exists(destCtx.partPath))
        {
            throw Fail("invalid_path", "part path is not a regular file");
        }
        try
        {
            File.Delete(destCtx.partPath);
        }
        catch (UnauthorizedAccessException err)
        {
            throw Fail("permission_denied", err.Message);
        }
        catch (IOException err)
        {
            throw Fail("io_error", err.Message);
        }
        if (File.Exists(destCtx.partPath)) throw Fail("io_error", "failed to delete part file");
    }

    private static string HeaderValue(List<Dictionary<string, object>> headers, string name)
    {
        if (headers == null) return "";
        string lower = name.ToLowerInvariant();
        for (int i = 0; i < headers.Count; i++)
        {
            string current = StringField(headers[i], "name").ToLowerInvariant();
            if (current == lower) return StringField(headers[i], "value");
        }
        return "";
    }

    private static Dictionary<string, object> ParseContentRange(string value)
    {
        Match match = Regex.Match((value ?? "").Trim(), "^bytes\\s+(\\d+)-(\\d+)/(\\d+|\\*)$",
            RegexOptions.IgnoreCase);
        if (!match.Success) return null;
        long start;
        long end;
        long total = -1L;
        if (!long.TryParse(match.Groups[1].Value, NumberStyles.None, CultureInfo.InvariantCulture, out start)
            || !long.TryParse(match.Groups[2].Value, NumberStyles.None, CultureInfo.InvariantCulture, out end))
        {
            return null;
        }
        if (match.Groups[3].Value != "*"
            && !long.TryParse(match.Groups[3].Value, NumberStyles.None, CultureInfo.InvariantCulture, out total))
        {
            return null;
        }
        if (start < 0L || end < start || (total >= 0L && end >= total)) return null;
        Dictionary<string, object> range = Map();
        range["start"] = start;
        range["end"] = end;
        range["total"] = total;
        return range;
    }

    private static Dictionary<string, object> ResponseMeta(List<Dictionary<string, object>> headers)
    {
        long bodyLength = 0L;
        Dictionary<string, object> contentRange = null;
        bool acceptRanges = false;
        bool chunked = false;
        bool lengthSeen = false;
        string etag = "";
        string lastModified = "";
        string location = "";
        string contentDisposition = "";
        for (int i = 0; i < headers.Count; i++)
        {
            string name = StringField(headers[i], "name").ToLowerInvariant();
            string value = StringField(headers[i], "value");
            if (name == "content-length")
            {
                string[] tokens = value.Split(',');
                for (int t = 0; t < tokens.Length; t++)
                {
                    string trimmed = tokens[t].Trim();
                    bool digits = trimmed.Length > 0;
                    for (int j = 0; digits && j < trimmed.Length; j++)
                    {
                        if (trimmed[j] < '0' || trimmed[j] > '9') digits = false;
                    }
                    if (!digits) throw Fail("network_error", "invalid Content-Length header: " + value);
                    long parsedLen;
                    if (!long.TryParse(trimmed, NumberStyles.None, CultureInfo.InvariantCulture, out parsedLen)
                        || parsedLen < 0L || parsedLen > MaxSafeInteger)
                    {
                        throw Fail("network_error", "Content-Length is out of range");
                    }
                    if (lengthSeen && parsedLen != bodyLength)
                    {
                        throw Fail("network_error", "conflicting Content-Length headers");
                    }
                    bodyLength = parsedLen;
                    lengthSeen = true;
                }
            }
            else if (name == "content-range" && contentRange == null)
            {
                contentRange = ParseContentRange(value);
            }
            else if (name == "accept-ranges")
            {
                if (value.ToLowerInvariant().IndexOf("bytes", StringComparison.Ordinal) >= 0) acceptRanges = true;
            }
            else if (name == "transfer-encoding")
            {
                if (value.ToLowerInvariant().IndexOf("chunked", StringComparison.Ordinal) >= 0) chunked = true;
            }
            else if (name == "etag" && etag.Length == 0)
            {
                etag = value;
            }
            else if (name == "last-modified" && lastModified.Length == 0)
            {
                lastModified = value;
            }
            else if (name == "location" && location.Length == 0)
            {
                location = value;
            }
            else if (name == "content-disposition" && contentDisposition.Length == 0)
            {
                contentDisposition = value;
            }
        }
        if (chunked)
        {
            bodyLength = 0L;
            lengthSeen = false;
        }
        long contentLength = bodyLength;
        if (contentRange != null)
        {
            acceptRanges = true;
            long total = ParseLongValue(contentRange["total"]);
            contentLength = total >= 0L ? total : 0L;
        }
        Dictionary<string, object> meta = Map();
        meta["headers"] = headers;
        meta["bodyLength"] = bodyLength;
        meta["contentLength"] = contentLength;
        meta["acceptRanges"] = acceptRanges;
        meta["etag"] = etag;
        meta["lastModified"] = lastModified;
        meta["location"] = location;
        meta["contentRange"] = contentRange;
        meta["chunked"] = chunked;
        meta["hasContentLength"] = lengthSeen;
        meta["contentDisposition"] = contentDisposition;
        return meta;
    }

    private static int PortFor(Uri uri)
    {
        if (uri.Port > 0) return uri.Port;
        return string.Equals(uri.Scheme, "https", StringComparison.OrdinalIgnoreCase) ? 443 : 80;
    }

    private static string HostHeaderFor(Uri uri)
    {
        string host = uri.Host ?? "";
        if (host.IndexOf(':') >= 0 && !host.StartsWith("[", StringComparison.Ordinal)) host = "[" + host + "]";
        int defaultPort = string.Equals(uri.Scheme, "https", StringComparison.OrdinalIgnoreCase) ? 443 : 80;
        int port = PortFor(uri);
        return port != defaultPort ? host + ":" + port.ToString(CultureInfo.InvariantCulture) : host;
    }

    private static string AuthorityFor(Uri uri)
    {
        string host = uri.Host ?? "";
        if (host.IndexOf(':') >= 0 && !host.StartsWith("[", StringComparison.Ordinal)) host = "[" + host + "]";
        return host + ":" + PortFor(uri).ToString(CultureInfo.InvariantCulture);
    }

    private static string OriginOf(Uri uri)
    {
        string scheme = (uri.Scheme ?? "").ToLowerInvariant();
        string host = (uri.Host ?? "").ToLowerInvariant();
        return scheme + "://" + host + ":" + PortFor(uri).ToString(CultureInfo.InvariantCulture);
    }

    private static List<Dictionary<string, object>> StripSensitiveHeaders(List<Dictionary<string, object>> headers)
    {
        List<Dictionary<string, object>> output = new List<Dictionary<string, object>>();
        if (headers == null) return output;
        for (int i = 0; i < headers.Count; i++)
        {
            string name = StringField(headers[i], "name").ToLowerInvariant();
            if (name == "authorization" || name == "cookie" || name == "proxy-authorization") continue;
            output.Add(headers[i]);
        }
        return output;
    }

    private static string BasicProxyAuth(DlParams paramsValue)
    {
        if (paramsValue.proxyUsername.Length == 0 && paramsValue.proxyPassword.Length == 0) return "";
        string credentials = paramsValue.proxyUsername + ":" + paramsValue.proxyPassword;
        return "Basic " + Convert.ToBase64String(Encoding.UTF8.GetBytes(credentials));
    }

    private static List<KeyValuePair<string, string>> RequestHeaderLines(
        List<Dictionary<string, object>> sourceHeaders, Uri uri, Dictionary<string, string> extra, string proxyAuth)
    {
        List<KeyValuePair<string, string>> lines = new List<KeyValuePair<string, string>>();
        if (sourceHeaders != null)
        {
            for (int i = 0; i < sourceHeaders.Count; i++)
            {
                string name = StringField(sourceHeaders[i], "name");
                string lower = name.ToLowerInvariant();
                if (lower == "host" || lower == "connection" || lower == "accept-encoding") continue;
                lines.Add(new KeyValuePair<string, string>(name, StringField(sourceHeaders[i], "value")));
            }
        }
        lines.Add(new KeyValuePair<string, string>("Host", HostHeaderFor(uri)));
        lines.Add(new KeyValuePair<string, string>("Connection", "close"));
        lines.Add(new KeyValuePair<string, string>("Accept-Encoding", "identity"));
        if (extra != null)
        {
            string range;
            if (extra.TryGetValue("Range", out range) && !string.IsNullOrEmpty(range))
            {
                lines.Add(new KeyValuePair<string, string>("Range", range));
            }
            string ifRange;
            if (extra.TryGetValue("If-Range", out ifRange) && !string.IsNullOrEmpty(ifRange))
            {
                lines.Add(new KeyValuePair<string, string>("If-Range", ifRange));
            }
        }
        if (!string.IsNullOrEmpty(proxyAuth))
        {
            lines.Add(new KeyValuePair<string, string>("Proxy-Authorization", proxyAuth));
        }
        return lines;
    }

    private static Uri ResolveRedirect(Uri current, string location)
    {
        try
        {
            Uri next = new Uri(current, location.Trim());
            return ValidateURL(next.AbsoluteUri);
        }
        catch (Exception err)
        {
            if (err is DlException) throw;
            throw Fail("network_error", "invalid redirect location: " + ErrorMessageOf(err));
        }
    }

    private static string PercentDecode(string value)
    {
        try
        {
            MemoryStream output = new MemoryStream();
            for (int i = 0; i < value.Length; i++)
            {
                char ch = value[i];
                if (ch == '%' && i + 2 < value.Length)
                {
                    int high = HexDigit(value[i + 1]);
                    int low = HexDigit(value[i + 2]);
                    if (high >= 0 && low >= 0)
                    {
                        output.WriteByte((byte)((high << 4) | low));
                        i += 2;
                        continue;
                    }
                }
                byte[] encoded = Encoding.UTF8.GetBytes(ch.ToString());
                output.Write(encoded, 0, encoded.Length);
            }
            return Encoding.UTF8.GetString(output.ToArray());
        }
        catch (Exception)
        {
            return value;
        }
    }

    private static int HexDigit(char ch)
    {
        if (ch >= '0' && ch <= '9') return ch - '0';
        if (ch >= 'a' && ch <= 'f') return ch - 'a' + 10;
        if (ch >= 'A' && ch <= 'F') return ch - 'A' + 10;
        return -1;
    }

    private static string FilenameHint(Uri uri, List<Dictionary<string, object>> headers)
    {
        string disposition = HeaderValue(headers, "content-disposition");
        if (disposition.Length > 0)
        {
            Match star = Regex.Match(disposition, "filename\\*\\s*=\\s*([^;]+)", RegexOptions.IgnoreCase);
            if (star.Success)
            {
                string value = star.Groups[1].Value.Trim();
                if (value.Length >= 2 && value.StartsWith("\"", StringComparison.Ordinal)
                    && value.EndsWith("\"", StringComparison.Ordinal))
                {
                    value = value.Substring(1, value.Length - 2);
                }
                int marker = value.IndexOf("''", StringComparison.Ordinal);
                if (marker >= 0) value = value.Substring(marker + 2);
                return PercentDecode(value);
            }
            Match plain = Regex.Match(disposition,
                "filename\\s*=\\s*\"([^\"]+)\"|filename\\s*=\\s*([^;]+)", RegexOptions.IgnoreCase);
            if (plain.Success)
            {
                string value = plain.Groups[1].Success ? plain.Groups[1].Value : plain.Groups[2].Value;
                return value == null ? "" : value.Trim();
            }
        }
        string rawPath = uri.AbsolutePath;
        if (string.IsNullOrEmpty(rawPath)) return "";
        string baseName = BaseName(rawPath);
        return baseName == "/" ? "" : baseName;
    }

    private static bool IsProxyTLSFailure(Exception err)
    {
        Exception current = err;
        while (current != null)
        {
            if (current is AuthenticationException) return true;
            current = current.InnerException;
        }
        return false;
    }

    private static bool IsTimeoutFailure(Exception err)
    {
        Exception current = err;
        while (current != null)
        {
            if (current is TimeoutException) return true;
            SocketException socketError = current as SocketException;
            if (socketError != null && (socketError.SocketErrorCode == SocketError.TimedOut
                || socketError.SocketErrorCode == SocketError.WouldBlock
                || socketError.SocketErrorCode == SocketError.TryAgain))
            {
                return true;
            }
            if (current is WebException && ((WebException)current).Status == WebExceptionStatus.Timeout) return true;
            current = current.InnerException;
        }
        return false;
    }

    private static string StripBrackets(string host)
    {
        if (!string.IsNullOrEmpty(host) && host.StartsWith("[", StringComparison.Ordinal)
            && host.EndsWith("]", StringComparison.Ordinal))
        {
            return host.Substring(1, host.Length - 2);
        }
        return host ?? "";
    }

    private static TcpClient OpenTcp(string host, int port, int timeoutMS, bool proxyPhase)
    {
        TcpClient client = new TcpClient();
        IAsyncResult pending = null;
        try
        {
            pending = client.BeginConnect(StripBrackets(host), port, null, null);
            if (!pending.AsyncWaitHandle.WaitOne(timeoutMS, false))
            {
                throw Fail(proxyPhase ? "proxy_connect_failed" : "timeout",
                    proxyPhase ? "proxy connection timed out" : "connection timed out");
            }
            client.EndConnect(pending);
            client.SendTimeout = timeoutMS;
            client.ReceiveTimeout = timeoutMS;
            return client;
        }
        catch (DlException)
        {
            try { client.Close(); } catch (Exception) { }
            throw;
        }
        catch (SocketException err)
        {
            try { client.Close(); } catch (Exception) { }
            if (proxyPhase) throw Fail("proxy_connect_failed", err.Message);
            if (err.SocketErrorCode == SocketError.TimedOut) throw Fail("timeout", "connection timed out");
            throw Fail("network_error", err.Message);
        }
        catch (Exception err)
        {
            try { client.Close(); } catch (Exception) { }
            if (proxyPhase) throw Fail("proxy_connect_failed", err.Message);
            throw Fail("network_error", err.Message);
        }
        finally
        {
            if (pending != null)
            {
                try { pending.AsyncWaitHandle.Close(); } catch (Exception) { }
            }
        }
    }

    private static void AttachRuntimeSocket(DlRuntime runtime, TcpClient client, NetworkStream stream)
    {
        if (runtime == null) return;
        lock (runtime.sync)
        {
            if (runtime.closeRequested)
            {
                try { client.Close(); } catch (Exception) { }
                throw Fail("interrupted", "download interrupted by plugin unload");
            }
            if (runtime.cancelRequested)
            {
                try { client.Close(); } catch (Exception) { }
                throw Fail("canceled", "download canceled");
            }
            runtime.socketClient = client;
            runtime.socketStream = stream;
        }
    }

    private static void ClearRuntimeSocket(DlRuntime runtime, TcpClient client)
    {
        if (runtime == null) return;
        lock (runtime.sync)
        {
            if (object.ReferenceEquals(runtime.socketClient, client))
            {
                runtime.socketClient = null;
                runtime.socketStream = null;
            }
        }
    }

    private static void WriteRawRequest(Stream stream, string method, string target,
        List<KeyValuePair<string, string>> headers)
    {
        try
        {
            StringBuilder request = new StringBuilder();
            request.Append(method).Append(' ').Append(target).Append(" HTTP/1.1\r\n");
            for (int i = 0; i < headers.Count; i++)
            {
                request.Append(headers[i].Key).Append(": ").Append(headers[i].Value).Append("\r\n");
            }
            request.Append("\r\n");
            byte[] bytes = Encoding.UTF8.GetBytes(request.ToString());
            stream.Write(bytes, 0, bytes.Length);
            stream.Flush();
        }
        catch (Exception err)
        {
            throw Fail("network_error", "failed to write HTTP request: " + ErrorMessageOf(err));
        }
    }

    private static byte[] ReadRawHeaderLine(Stream input, int maxLine, ref int totalBytes)
    {
        MemoryStream buffer = new MemoryStream();
        while (true)
        {
            int value = input.ReadByte();
            if (value < 0)
            {
                if (buffer.Length == 0) return null;
                break;
            }
            buffer.WriteByte((byte)value);
            if (value == '\n') break;
            if (buffer.Length > maxLine + 2) throw Fail("network_error", "HTTP response header line exceeds 16 KiB");
        }
        byte[] raw = buffer.ToArray();
        int length = raw.Length;
        if (length > 0 && raw[length - 1] == '\n') length--;
        if (length > 0 && raw[length - 1] == '\r') length--;
        if (length > maxLine) throw Fail("network_error", "HTTP response header line exceeds 16 KiB");
        totalBytes += raw.Length;
        if (totalBytes > MaxResponseHeaderBytes) throw Fail("network_error", "HTTP response headers exceed 128 KiB");
        byte[] trimmed = new byte[length];
        Array.Copy(raw, trimmed, length);
        return trimmed;
    }

    private static DlRawHead ReadRawHead(Stream input)
    {
        int totalBytes = 0;
        byte[] statusBytes = ReadRawHeaderLine(input, MaxResponseHeaderLine, ref totalBytes);
        if (statusBytes == null) throw Fail("network_error", "connection closed before HTTP response");
        string statusLine = Encoding.UTF8.GetString(statusBytes).Trim();
        Match statusMatch = Regex.Match(statusLine, "^HTTP/[0-9.]+\\s+([0-9]{3})(?:\\s.*)?$", RegexOptions.IgnoreCase);
        if (!statusMatch.Success) throw Fail("network_error", "invalid HTTP status line: " + statusLine);
        DlRawHead head = new DlRawHead();
        head.status = int.Parse(statusMatch.Groups[1].Value, CultureInfo.InvariantCulture);
        head.headers = new List<Dictionary<string, object>>();
        while (true)
        {
            byte[] lineBytes = ReadRawHeaderLine(input, MaxResponseHeaderLine, ref totalBytes);
            if (lineBytes == null) throw Fail("network_error", "connection closed while reading HTTP headers");
            string line = Encoding.UTF8.GetString(lineBytes);
            if (line.Length == 0) break;
            if (line[0] == ' ' || line[0] == '\t')
            {
                if (head.headers.Count > 0)
                {
                    Dictionary<string, object> last = head.headers[head.headers.Count - 1];
                    last["value"] = StringField(last, "value") + " " + line.Trim();
                }
                continue;
            }
            int colon = line.IndexOf(':');
            if (colon <= 0) throw Fail("network_error", "invalid HTTP response header: " + line);
            Dictionary<string, object> entry = Map();
            entry["name"] = line.Substring(0, colon).Trim();
            entry["value"] = line.Substring(colon + 1).Trim();
            head.headers.Add(entry);
        }
        return head;
    }

    private static void ProxyConnect(Stream stream, DlParams paramsValue, Uri target)
    {
        string authority = AuthorityFor(target);
        List<KeyValuePair<string, string>> headers = new List<KeyValuePair<string, string>>();
        headers.Add(new KeyValuePair<string, string>("Host", authority));
        string auth = BasicProxyAuth(paramsValue);
        if (auth.Length > 0) headers.Add(new KeyValuePair<string, string>("Proxy-Authorization", auth));
        try
        {
            WriteRawRequest(stream, "CONNECT", authority, headers);
            DlRawHead head = ReadRawHead(stream);
            while (head.status >= 100 && head.status < 200)
            {
                head = ReadRawHead(stream);
            }
            if (head.status < 200 || head.status >= 300)
            {
                throw Fail("proxy_connect_failed", "proxy CONNECT returned HTTP " + head.status);
            }
        }
        catch (Exception err)
        {
            if (err is DlException && ErrorCodeOf(err) == "proxy_connect_failed") throw;
            if (IsTimeoutFailure(err)) throw Fail("proxy_connect_failed", "proxy CONNECT timed out");
            throw Fail("proxy_connect_failed", ErrorMessageOf(err));
        }
    }

    private static Stream WrapTLS(Stream plain, DlParams paramsValue, Uri target, DlRuntime runtime)
    {
        string host = StripBrackets(target.Host);
        RemoteCertificateValidationCallback callback = delegate(object sender, X509Certificate certificate,
            X509Chain chain, SslPolicyErrors errors)
        {
            return !paramsValue.verifyTLS || errors == SslPolicyErrors.None;
        };
        try
        {
            SslStream ssl = new SslStream(plain, false, callback);
#if NET8_0_OR_GREATER
            SslClientAuthenticationOptions options = new SslClientAuthenticationOptions();
            options.TargetHost = host;
            options.EnabledSslProtocols = SslProtocols.None;
            options.CertificateRevocationCheckMode = X509RevocationMode.NoCheck;
            options.RemoteCertificateValidationCallback = callback;
            ssl.AuthenticateAsClient(options);
#else
            ssl.AuthenticateAsClient(host, null, LegacyTlsProtocols(), false);
#endif
            if (runtime != null && runtime.socketClient != null)
            {
                runtime.socketClient.ReceiveTimeout = paramsValue.readTimeoutMS;
                runtime.socketClient.SendTimeout = paramsValue.readTimeoutMS;
            }
            SetStreamTimeouts(ssl, runtime, paramsValue.readTimeoutMS);
            return ssl;
        }
        catch (Exception err)
        {
            try { plain.Close(); } catch (Exception) { }
            if (runtime != null && runtime.closeRequested)
            {
                throw Fail("interrupted", "download interrupted by plugin unload");
            }
            if (runtime != null && runtime.cancelRequested) throw Fail("canceled", "download canceled");
            throw Fail("tls_failed", ErrorMessageOf(err));
        }
    }

    private static SslProtocols LegacyTlsProtocols()
    {
        int flags = 0;
        string[] names = new string[] { "Tls", "Tls11", "Tls12" };
        for (int i = 0; i < names.Length; i++)
        {
            FieldInfo field = typeof(SslProtocols).GetField(names[i]);
            if (field == null) continue;
            try
            {
                flags |= Convert.ToInt32(field.GetValue(null), CultureInfo.InvariantCulture);
            }
            catch (Exception)
            {
            }
        }
        return flags == 0 ? SslProtocols.Default : (SslProtocols)flags;
    }

    private static DlResponse OpenRawResponse(DlParams paramsValue, Uri uri, string method,
        List<KeyValuePair<string, string>> headers, DlRuntime runtime)
    {
        TcpClient client = null;
        Stream stream = null;
        try
        {
            bool https = string.Equals(uri.Scheme, "https", StringComparison.OrdinalIgnoreCase);
            bool proxy = paramsValue.proxyUri != null;
            if (proxy)
            {
                client = OpenTcp(paramsValue.proxyUri.Host, PortFor(paramsValue.proxyUri),
                    paramsValue.connectTimeoutMS, true);
                NetworkStream network = client.GetStream();
                AttachRuntimeSocket(runtime, client, network);
                stream = network;
                if (https)
                {
                    ProxyConnect(stream, paramsValue, uri);
                    stream = WrapTLS(stream, paramsValue, uri, runtime);
                }
            }
            else
            {
                client = OpenTcp(uri.Host, PortFor(uri), paramsValue.connectTimeoutMS, false);
                NetworkStream network = client.GetStream();
                AttachRuntimeSocket(runtime, client, network);
                stream = network;
                if (https) stream = WrapTLS(stream, paramsValue, uri, runtime);
            }
            client.ReceiveTimeout = paramsValue.readTimeoutMS;
            client.SendTimeout = paramsValue.readTimeoutMS;
            SetStreamTimeouts(stream, runtime, paramsValue.readTimeoutMS);
            string target = uri.PathAndQuery;
            if (string.IsNullOrEmpty(target)) target = "/";
            List<KeyValuePair<string, string>> wireHeaders = new List<KeyValuePair<string, string>>(headers);
            if (proxy && !https)
            {
                string scheme = (uri.Scheme ?? "").ToLowerInvariant();
                target = scheme + "://" + HostHeaderFor(uri) + target;
                string auth = BasicProxyAuth(paramsValue);
                if (auth.Length > 0)
                {
                    wireHeaders.Add(new KeyValuePair<string, string>("Proxy-Authorization", auth));
                }
            }
            WriteRawRequest(stream, method, target, wireHeaders);
            DlRawHead head = ReadRawHead(stream);
            while (head.status >= 100 && head.status < 200 && head.status != 101)
            {
                head = ReadRawHead(stream);
            }
            if (proxy && head.status == 407)
            {
                throw Fail("proxy_connect_failed", "HTTP proxy returned 407");
            }
            Dictionary<string, object> meta = ResponseMeta(head.headers);
            int mode = Convert.ToBoolean(meta["chunked"], CultureInfo.InvariantCulture)
                ? 2 : (Convert.ToBoolean(meta["hasContentLength"], CultureInfo.InvariantCulture) ? 1 : 0);
            long bodyLength = ParseLongValue(meta["bodyLength"]);
            DlRawBodyReader reader = new DlRawBodyReader(stream, mode, bodyLength);
            DlResponse response = new DlResponse();
            response.status = head.status;
            response.headers = head.headers;
            response.meta = meta;
            response.reader = reader;
            response.runtime = runtime;
            TcpClient closeClient = client;
            Stream closeStream = stream;
            response.closeAction = delegate()
            {
                try { closeStream.Close(); } catch (Exception) { }
                try { closeClient.Close(); } catch (Exception) { }
                ClearRuntimeSocket(runtime, closeClient);
            };
            return response;
        }
        catch (Exception err)
        {
            try { if (stream != null) stream.Close(); } catch (Exception) { }
            try { if (client != null) client.Close(); } catch (Exception) { }
            ClearRuntimeSocket(runtime, client);
            if (runtime != null && runtime.closeRequested)
            {
                throw Fail("interrupted", "download interrupted by plugin unload");
            }
            if (runtime != null && runtime.cancelRequested) throw Fail("canceled", "download canceled");
            if (err is DlException) throw;
            if (IsProxyTLSFailure(err)) throw Fail("tls_failed", ErrorMessageOf(err));
            if (IsTimeoutFailure(err)) throw Fail("timeout", ErrorMessageOf(err));
            throw Fail("network_error", ErrorMessageOf(err));
        }
    }

#if NET8_0_OR_GREATER
    private static List<Dictionary<string, object>> CollectHttpHeaders(HttpResponseMessage response)
    {
        List<Dictionary<string, object>> headers = new List<Dictionary<string, object>>();
        foreach (KeyValuePair<string, IEnumerable<string>> header in response.Headers)
        {
            foreach (string value in header.Value)
            {
                string text = value ?? "";
                if (Utf8Length(header.Key) + 2 + Utf8Length(text) > MaxResponseHeaderLine)
                {
                    throw Fail("network_error", "HTTP response header line exceeds 16 KiB");
                }
                Dictionary<string, object> entry = Map();
                entry["name"] = header.Key;
                entry["value"] = text;
                headers.Add(entry);
            }
        }
        foreach (KeyValuePair<string, IEnumerable<string>> header in response.Content.Headers)
        {
            foreach (string value in header.Value)
            {
                string text = value ?? "";
                if (Utf8Length(header.Key) + 2 + Utf8Length(text) > MaxResponseHeaderLine)
                {
                    throw Fail("network_error", "HTTP response header line exceeds 16 KiB");
                }
                Dictionary<string, object> entry = Map();
                entry["name"] = header.Key;
                entry["value"] = text;
                headers.Add(entry);
            }
        }
        return headers;
    }

    private static DlResponse OpenHttpClientResponse(DlParams paramsValue, Uri uri, string method,
        List<KeyValuePair<string, string>> headers, DlRuntime runtime)
    {
        SocketsHttpHandler handler = new SocketsHttpHandler();
        HttpClient client = null;
        CancellationTokenSource cancelSource = null;
        HttpResponseMessage response = null;
        try
        {
            handler.AllowAutoRedirect = false;
            handler.UseCookies = false;
            handler.AutomaticDecompression = DecompressionMethods.None;
            handler.MaxResponseHeadersLength = 128;
            handler.ConnectTimeout = TimeSpan.FromMilliseconds(paramsValue.connectTimeoutMS);
            if (paramsValue.proxyUri != null)
            {
                handler.UseProxy = true;
                WebProxy proxy = new WebProxy(paramsValue.proxyUri);
                if (paramsValue.proxyUsername.Length > 0 || paramsValue.proxyPassword.Length > 0)
                {
                    proxy.Credentials = new NetworkCredential(paramsValue.proxyUsername, paramsValue.proxyPassword);
                }
                handler.Proxy = proxy;
            }
            else
            {
                handler.UseProxy = false;
            }
            SslClientAuthenticationOptions sslOptions = new SslClientAuthenticationOptions();
            sslOptions.RemoteCertificateValidationCallback = delegate(object sender, X509Certificate certificate,
                X509Chain chain, SslPolicyErrors errors)
            {
                return !paramsValue.verifyTLS || errors == SslPolicyErrors.None;
            };
            handler.SslOptions = sslOptions;
            client = new HttpClient(handler, true);
            client.Timeout = Timeout.InfiniteTimeSpan;
            cancelSource = new CancellationTokenSource();
            if (runtime != null)
            {
                lock (runtime.sync)
                {
                    runtime.cancelSource = cancelSource;
                    if (runtime.closeRequested) throw Fail("interrupted", "download interrupted by plugin unload");
                    if (runtime.cancelRequested) throw Fail("canceled", "download canceled");
                }
            }
            HttpRequestMessage request = new HttpRequestMessage(new HttpMethod(method), uri);
            request.Version = HttpVersion.Version11;
            request.VersionPolicy = HttpVersionPolicy.RequestVersionExact;
            for (int i = 0; i < headers.Count; i++)
            {
                string name = headers[i].Key;
                string value = headers[i].Value;
                if (string.Equals(name, "Host", StringComparison.OrdinalIgnoreCase))
                {
                    request.Headers.Host = value;
                }
                else if (string.Equals(name, "Connection", StringComparison.OrdinalIgnoreCase))
                {
                    if (string.Equals(value.Trim(), "close", StringComparison.OrdinalIgnoreCase))
                    {
                        request.Headers.ConnectionClose = true;
                    }
                }
                else
                {
                    request.Headers.TryAddWithoutValidation(name, value);
                }
            }
            if (paramsValue.proxyUri != null && string.Equals(uri.Scheme, "http", StringComparison.OrdinalIgnoreCase))
            {
                string proxyAuth = BasicProxyAuth(paramsValue);
                if (proxyAuth.Length > 0)
                {
                    request.Headers.TryAddWithoutValidation("Proxy-Authorization", proxyAuth);
                }
            }
            CancellationTokenSource headerWait = CancellationTokenSource.CreateLinkedTokenSource(cancelSource.Token);
            try
            {
                headerWait.CancelAfter(paramsValue.readTimeoutMS);
                response = client.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, headerWait.Token)
                    .GetAwaiter().GetResult();
            }
            finally
            {
                headerWait.Dispose();
                request.Dispose();
            }
            if (paramsValue.proxyUri != null && response.StatusCode == HttpStatusCode.ProxyAuthenticationRequired)
            {
                throw Fail("proxy_connect_failed", "HTTP proxy returned 407");
            }
            List<Dictionary<string, object>> responseHeaders = CollectHttpHeaders(response);
            Dictionary<string, object> meta = ResponseMeta(responseHeaders);
            Stream body = response.Content.ReadAsStreamAsync().GetAwaiter().GetResult();
            if (runtime != null)
            {
                lock (runtime.sync)
                {
                    runtime.response = response;
                    runtime.responseStream = body;
                }
            }
            DlHttpClientBodyReader reader = new DlHttpClientBodyReader(body, runtime);
            DlResponse result = new DlResponse();
            result.status = (int)response.StatusCode;
            result.headers = responseHeaders;
            result.meta = meta;
            result.reader = reader;
            result.runtime = runtime;
            HttpResponseMessage closeResponse = response;
            HttpClient closeClient = client;
            CancellationTokenSource closeSource = cancelSource;
            Stream closeBody = body;
            result.closeAction = delegate()
            {
                try { closeBody.Close(); } catch (Exception) { }
                try { closeResponse.Dispose(); } catch (Exception) { }
                try { closeSource.Cancel(); } catch (Exception) { }
                try { closeClient.Dispose(); } catch (Exception) { }
                if (runtime != null)
                {
                    lock (runtime.sync)
                    {
                        if (object.ReferenceEquals(runtime.response, closeResponse))
                        {
                            runtime.response = null;
                            runtime.responseStream = null;
                            runtime.cancelSource = null;
                        }
                    }
                }
            };
            return result;
        }
        catch (Exception err)
        {
            if (response != null)
            {
                try { response.Dispose(); } catch (Exception) { }
            }
            if (cancelSource != null)
            {
                try { cancelSource.Cancel(); } catch (Exception) { }
                try { cancelSource.Dispose(); } catch (Exception) { }
            }
            if (client != null)
            {
                try { client.Dispose(); } catch (Exception) { }
            }
            if (runtime != null)
            {
                lock (runtime.sync)
                {
                    runtime.response = null;
                    runtime.responseStream = null;
                    runtime.cancelSource = null;
                }
            }
            if (runtime != null && runtime.closeRequested)
                throw Fail("interrupted", "download interrupted by plugin unload");
            if (runtime != null && runtime.cancelRequested) throw Fail("canceled", "download canceled");
            if (err is DlException) throw;
            if (IsProxyTLSFailure(err)) throw Fail("tls_failed", ErrorMessageOf(err));
            if (paramsValue.proxyUri != null)
            {
                HttpRequestException httpErr = err as HttpRequestException;
                if ((httpErr != null && (httpErr.HttpRequestError == HttpRequestError.ProxyTunnelError
                    || httpErr.HttpRequestError == HttpRequestError.ConnectionError
                    || httpErr.HttpRequestError == HttpRequestError.NameResolutionError))
                    || err is SocketException)
                {
                    throw Fail("proxy_connect_failed", ErrorMessageOf(err));
                }
            }
            if (err is TaskCanceledException || err is OperationCanceledException)
            {
                if (paramsValue.proxyUri != null) throw Fail("proxy_connect_failed", "proxy connection timed out");
                throw Fail("timeout", "request timed out");
            }
            if (IsTimeoutFailure(err)) throw Fail("timeout", ErrorMessageOf(err));
            throw Fail("network_error", ErrorMessageOf(err));
        }
    }
#endif

    private static DlResponse OpenResponse(DlParams paramsValue, Uri uri, string method,
        List<KeyValuePair<string, string>> headers, DlRuntime runtime)
    {
#if NET8_0_OR_GREATER
        return OpenHttpClientResponse(paramsValue, uri, method, headers, runtime);
#else
        return OpenRawResponse(paramsValue, uri, method, headers, runtime);
#endif
    }

    private static void CloseResponse(DlResponse response)
    {
        if (response != null) response.Close();
    }

    private static bool PrepareBodyRead(DlStreamContext ctx)
    {
        DlRuntime runtime = ctx.runtime;
        if (runtime != null)
        {
            if (runtime.closeRequested)
            {
                ctx.bodyErrorCode = "interrupted";
                ctx.bodyErrorMessage = "download interrupted by plugin unload";
                return false;
            }
            if (runtime.cancelRequested)
            {
                ctx.bodyErrorCode = "canceled";
                ctx.bodyErrorMessage = "download canceled";
                return false;
            }
        }
        long now = DateTime.UtcNow.Ticks;
        if (ctx.sliceMode && now >= ctx.deadlineTicks)
        {
            ctx.pauseReason = "slice";
            return false;
        }
        if (ctx.maxAllowed != MaxSafeInteger && ctx.written >= ctx.maxAllowed)
        {
            ctx.pauseReason = "max_bytes_exceeded";
            return false;
        }
        if (ctx.sliceMode && ctx.written >= ctx.sliceBytes)
        {
            ctx.pauseReason = "slice";
            return false;
        }
        return true;
    }

    private static int AcceptBodyChunk(byte[] buffer, int length, DlStreamContext ctx)
    {
        if (length <= 0) return 0;
        int limit = length;
        string reason = "";
        if (ctx.maxAllowed != MaxSafeInteger)
        {
            long remainingMax = ctx.maxAllowed - ctx.written;
            if (remainingMax <= 0L)
            {
                ctx.pauseReason = "max_bytes_exceeded";
                return 0;
            }
            if (remainingMax < limit)
            {
                limit = (int)remainingMax;
                reason = "max_bytes_exceeded";
            }
        }
        if (ctx.sliceMode)
        {
            long remainingSlice = ctx.sliceBytes - ctx.written;
            if (remainingSlice <= 0L)
            {
                ctx.pauseReason = "slice";
                return 0;
            }
            if (remainingSlice < limit)
            {
                limit = (int)remainingSlice;
                reason = "slice";
            }
        }
        try
        {
            ctx.output.Write(buffer, 0, limit);
        }
        catch (Exception err)
        {
            throw Fail("io_error", ErrorMessageOf(err));
        }
        ctx.written += limit;
        long absolute = ctx.offset + ctx.written;
        lock (ctx.task)
        {
            ctx.task["bytes_downloaded"] = absolute;
            ctx.task["next_offset"] = absolute;
        }
        if (ctx.bodyLengthKnown && ctx.written >= ctx.bodyLength)
        {
            ctx.bodyComplete = true;
            return limit;
        }
        if (limit < length)
        {
            ctx.pauseReason = reason;
            return limit;
        }
        return limit;
    }

    private static int BodyReadSize(DlStreamContext ctx)
    {
        long want = BufferSize;
        long maxAllowed = ctx.maxAllowed;
        if (maxAllowed != MaxSafeInteger)
        {
            long remainingMax = maxAllowed - ctx.written;
            if (remainingMax < want) want = remainingMax;
        }
        if (ctx.sliceMode)
        {
            long remainingSlice = ctx.sliceBytes - ctx.written;
            if (remainingSlice < want) want = remainingSlice;
        }
        if (want < 1L) return 1;
        if (want > BufferSize) return BufferSize;
        return (int)want;
    }

    private static int BodyReadTimeoutMS(DlStreamContext ctx)
    {
        int wait = ctx.readTimeoutMS;
        if (ctx.sliceMode)
        {
            long remainingTicks = ctx.deadlineTicks - DateTime.UtcNow.Ticks;
            long tickMS = TimeSpan.TicksPerMillisecond;
            long remainingMS = remainingTicks <= 0L ? 1L : (remainingTicks + tickMS - 1L) / tickMS;
            if (remainingMS < 1L) remainingMS = 1L;
            if (remainingMS < wait) wait = (int)Math.Min((long)int.MaxValue, remainingMS);
        }
        return wait < 1 ? 1 : wait;
    }

    private static DlStreamResult StreamBody(DlResponse response, DlParams paramsValue,
        Dictionary<string, object> task, Stream output, long offset, long deadlineTicks,
        bool sliceMode, DlRuntime runtime)
    {
        DlStreamContext ctx = new DlStreamContext();
        ctx.reader = response.reader;
        ctx.output = output;
        ctx.task = task;
        ctx.runtime = runtime;
        ctx.offset = offset;
        ctx.written = 0L;
        long maxBytes = paramsValue.maxBytes;
        ctx.maxAllowed = maxBytes > 0L ? Math.Max(0L, maxBytes - offset) : MaxSafeInteger;
        ctx.sliceMode = sliceMode;
        ctx.sliceBytes = paramsValue.sliceBytes;
        ctx.readTimeoutMS = paramsValue.readTimeoutMS;
        ctx.deadlineTicks = deadlineTicks;
        ctx.bodyLength = ParseLongValue(response.meta["bodyLength"]);
        bool chunked = Convert.ToBoolean(response.meta["chunked"], CultureInfo.InvariantCulture);
        bool hasLength = Convert.ToBoolean(response.meta["hasContentLength"], CultureInfo.InvariantCulture);
        ctx.bodyLengthKnown = !chunked && hasLength && ctx.bodyLength > 0L;
        byte[] buffer = new byte[BufferSize];
        try
        {
            while (true)
            {
                if (!PrepareBodyRead(ctx)) break;
                int want = BodyReadSize(ctx);
                int timeoutMS = BodyReadTimeoutMS(ctx);
                int count = ctx.reader.ReadChunk(buffer, 0, want, timeoutMS, runtime);
                if (count <= 0)
                {
                    ctx.bodyComplete = true;
                    break;
                }
                AcceptBodyChunk(buffer, count, ctx);
                if (ctx.bodyComplete || ctx.pauseReason.Length > 0) break;
            }
        }
        catch (DlException err)
        {
            if (ErrorCodeOf(err) == "timeout" && sliceMode && DateTime.UtcNow.Ticks >= deadlineTicks)
            {
                ctx.pauseReason = "slice";
            }
            else
            {
                ctx.bodyErrorCode = ErrorCodeOf(err);
                ctx.bodyErrorMessage = ErrorMessageOf(err);
            }
        }
        catch (Exception err)
        {
            if (runtime != null && runtime.closeRequested)
            {
                ctx.bodyErrorCode = "interrupted";
                ctx.bodyErrorMessage = "download interrupted by plugin unload";
            }
            else if (runtime != null && runtime.cancelRequested)
            {
                ctx.bodyErrorCode = "canceled";
                ctx.bodyErrorMessage = "download canceled";
            }
            else
            {
                ctx.bodyErrorCode = "network_error";
                ctx.bodyErrorMessage = ErrorMessageOf(err);
            }
        }
        DlStreamResult result = new DlStreamResult();
        result.written = ctx.written;
        result.pauseReason = ctx.pauseReason;
        result.bodyErrorCode = ctx.bodyErrorCode;
        result.bodyErrorMessage = ctx.bodyErrorMessage;
        result.bodyComplete = ctx.bodyComplete;
        return result;
    }

    private static string HashFile(string path)
    {
        FileStream input = null;
        try
        {
            using (SHA256 digest = SHA256.Create())
            {
                input = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read);
                byte[] buffer = new byte[BufferSize];
                while (true)
                {
                    int count = input.Read(buffer, 0, buffer.Length);
                    if (count <= 0) break;
                    digest.TransformBlock(buffer, 0, count, null, 0);
                }
                digest.TransformFinalBlock(new byte[0], 0, 0);
                return Hex(digest.Hash);
            }
        }
        catch (Exception err)
        {
            throw Fail("io_error", "failed to hash part file: " + ErrorMessageOf(err));
        }
        finally
        {
            if (input != null)
            {
                try { input.Close(); } catch (Exception) { }
            }
        }
    }

    [DllImport("kernel32.dll", EntryPoint = "FlushFileBuffers", SetLastError = true)]
    private static extern bool NativeFlushFileBuffers(IntPtr handle);

    [DllImport("libc", EntryPoint = "fsync", CallingConvention = CallingConvention.Cdecl, SetLastError = true)]
    private static extern int NativeFsync(int fd);

    private static void FlushToDisk(FileStream stream)
    {
        if (stream == null) return;
        stream.Flush();
#if NET8_0_OR_GREATER
        stream.Flush(true);
#else
        try
        {
            IntPtr handle = stream.SafeFileHandle.DangerousGetHandle();
            if (IsWindows) NativeFlushFileBuffers(handle);
            else NativeFsync(handle.ToInt32());
        }
        catch (Exception)
        {
        }
#endif
    }

    private static void AtomicReplace(string partPath, string destPath, bool overwrite)
    {
        if (PathExistsNoFollow(destPath) && !overwrite)
        {
            throw Fail("already_exists", "destination file appeared during download: " + destPath);
        }
#if NET8_0_OR_GREATER
        try
        {
            File.Move(partPath, destPath, overwrite);
            return;
        }
        catch (Exception err)
        {
            throw Fail("io_error", "atomic replace failed for " + destPath + ": " + ErrorMessageOf(err));
        }
#else
        if (IsWindows)
        {
            uint flags = overwrite ? 9u : 8u;
            if (NativeMoveFileEx(partPath, destPath, flags)) return;
            throw Fail("io_error", "atomic replace failed for " + destPath);
        }
        try
        {
            if (NativeRename(partPath, destPath) == 0) return;
        }
        catch (DllNotFoundException)
        {
            if (overwrite && File.Exists(destPath)) File.Delete(destPath);
            File.Move(partPath, destPath);
            return;
        }
        catch (EntryPointNotFoundException)
        {
            if (overwrite && File.Exists(destPath)) File.Delete(destPath);
            File.Move(partPath, destPath);
            return;
        }
        throw Fail("io_error", "atomic replace failed for " + destPath);
#endif
    }

    [DllImport("kernel32.dll", EntryPoint = "MoveFileExW", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool NativeMoveFileEx(string existingPath, string newPath, uint flags);

    [DllImport("libc", EntryPoint = "rename", CallingConvention = CallingConvention.Cdecl, SetLastError = true)]
    private static extern int NativeRename(string oldPath, string newPath);

    private static void UpdateBasicResponseState(Dictionary<string, object> task, Uri current, int status,
        List<Dictionary<string, object>> responseHeaders)
    {
        lock (task)
        {
            task["http_status"] = status;
            task["final_url"] = current.AbsoluteUri;
            task["response_headers"] = responseHeaders;
            task["updated_at"] = UtcNowISO();
        }
    }

    private static void UpdateValidatorState(Dictionary<string, object> task, Dictionary<string, object> meta,
        bool preserveExisting)
    {
        lock (task)
        {
            task["accept_ranges"] = meta["acceptRanges"];
            string etag = StringField(meta, "etag");
            string lastModified = StringField(meta, "lastModified");
            if (!preserveExisting || etag.Length > 0) task["etag"] = etag;
            if (!preserveExisting || lastModified.Length > 0) task["last_modified"] = lastModified;
            task["updated_at"] = UtcNowISO();
        }
    }

    private static void MarkResumeInvalidated(Dictionary<string, object> task)
    {
        lock (task)
        {
            task["resume_invalidated"] = true;
        }
    }

    private static void ValidateResumeResponse(DlParams paramsValue, Dictionary<string, object> task,
        int status, Dictionary<string, object> meta, long existingOffset)
    {
        if (status == 416)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "server rejected resume range");
        }
        if (status == 200)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "server returned 200 for a resumed request");
        }
        if (status != 206)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "server returned HTTP " + status + " for a resumed request");
        }
        Dictionary<string, object> range = meta["contentRange"] as Dictionary<string, object>;
        if (range == null || ParseLongValue(range["start"]) != existingOffset)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "Content-Range start does not match the existing part offset");
        }
        long total = ParseLongValue(range["total"]);
        if (total >= 0L && paramsValue.expectedTotalBytes > 0L && total != paramsValue.expectedTotalBytes)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "resource total size changed");
        }
        string etag = StringField(meta, "etag");
        if (paramsValue.resumeETag.Length > 0 && etag.Length > 0 && paramsValue.resumeETag != etag)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "resource ETag changed");
        }
        string lastModified = StringField(meta, "lastModified");
        if (paramsValue.resumeLastModified.Length > 0 && lastModified.Length > 0
            && paramsValue.resumeLastModified != lastModified)
        {
            MarkResumeInvalidated(task);
            throw Fail("resume_invalidated", "resource Last-Modified changed");
        }
        if (total >= 0L)
        {
            lock (task)
            {
                task["total_bytes"] = total;
                task["total_bytes_known"] = true;
            }
        }
    }

    private static void ValidateFreshResponse(DlParams paramsValue, Dictionary<string, object> task,
        int status, Dictionary<string, object> meta)
    {
        if (status == 206)
        {
            Dictionary<string, object> range = meta["contentRange"] as Dictionary<string, object>;
            if (range == null || ParseLongValue(range["start"]) != 0L
                || ParseLongValue(range["total"]) <= 0L
                || ParseLongValue(range["end"]) + 1L != ParseLongValue(range["total"]))
            {
                throw Fail("network_error", "unexpected partial 206 response without Range request");
            }
        }
        else if (status != 200)
        {
            throw Fail("http_status_error", "HTTP status " + status);
        }
        long contentLength = ParseLongValue(meta["contentLength"]);
        if (contentLength > 0L)
        {
            lock (task)
            {
                task["total_bytes"] = contentLength;
                task["total_bytes_known"] = true;
            }
            if (paramsValue.expectedTotalBytes > 0L && paramsValue.expectedTotalBytes != contentLength)
            {
                MarkResumeInvalidated(task);
                throw Fail("resume_invalidated", "resource total size differs from expected_total_bytes");
            }
        }
    }

    private static void RecordSliceProgress(Dictionary<string, object> task, long nextOffset)
    {
        string now = UtcNowISO();
        lock (task)
        {
            task["slice_completed"] = true;
            task["status"] = "running";
            task["next_offset"] = nextOffset;
            task["bytes_downloaded"] = nextOffset;
            string started = StringField(task, "started_at");
            if (started.Length == 0)
            {
                task["started_at"] = now;
                started = now;
            }
            task["updated_at"] = now;
            long elapsed = Math.Max(1L,
                (DateTime.UtcNow.Ticks - ParseISOTicks(started)) / TimeSpan.TicksPerMillisecond);
            task["speed_bytes_per_sec"] = nextOffset * 1000L / elapsed;
        }
    }

    private static void MarkCompleted(Dictionary<string, object> task, Uri current, long finalSize)
    {
        string finished = UtcNowISO();
        lock (task)
        {
            task["final_url"] = current.AbsoluteUri;
            task["status"] = "completed";
            task["slice_completed"] = true;
            task["total_bytes"] = finalSize;
            task["total_bytes_known"] = true;
            task["can_retry"] = false;
            task["resume_invalidated"] = false;
            task["finished_at"] = finished;
            task["updated_at"] = finished;
            task["speed_bytes_per_sec"] = 0L;
        }
        Dictionary<string, object> eventData = Map();
        eventData["bytes_downloaded"] = finalSize.ToString(CultureInfo.InvariantCulture);
        AddEvent(task, "info", "complete", "Download completed", eventData);
    }

    private DlResult FetchToPart(DlParams paramsValue, Dictionary<string, object> task, DlDestCtx destCtx)
    {
        string taskID = StringField(task, "id");
        string partPath = destCtx.partPath;
        string destPath = destCtx.destPath;
        bool restart = paramsValue.restart;
        bool resume = paramsValue.resume;
        long existingOffset = 0L;
        if (!restart && resume && PathExistsNoFollow(partPath))
        {
            if (IsSymbolicLink(partPath) || !File.Exists(partPath))
            {
                throw Fail("invalid_path", "part path is not a regular file");
            }
            FileInfo partInfo = new FileInfo(partPath);
            existingOffset = partInfo.Length;
        }
        if (paramsValue.maxBytes > 0L && existingOffset > paramsValue.maxBytes)
        {
            throw Fail("max_bytes_exceeded", "existing part exceeds max_bytes");
        }
        Uri current = ValidateURL(paramsValue.url);
        string currentOrigin = OriginOf(current);
        List<Dictionary<string, object>> headers = CopyHeaderList(paramsValue.headers);
        int redirectCount = 0;
        bool sliceMode = paramsValue.chunked;
        while (true)
        {
            DlRuntime runtime = GetRuntime(taskID);
            if (runtime != null && runtime.closeRequested)
            {
                throw Fail("interrupted", "download interrupted by plugin unload");
            }
            if (runtime != null && runtime.cancelRequested)
            {
                throw Fail("canceled", "download canceled");
            }
            Dictionary<string, string> extra = new Dictionary<string, string>(StringComparer.Ordinal);
            if (existingOffset > 0L)
            {
                extra["Range"] = "bytes=" + existingOffset.ToString(CultureInfo.InvariantCulture) + "-";
                string trimmedETag = (paramsValue.resumeETag ?? "").Trim();
                if (trimmedETag.Length > 0
                    && !trimmedETag.StartsWith("W/", StringComparison.OrdinalIgnoreCase))
                {
                    extra["If-Range"] = trimmedETag;
                }
                else if (paramsValue.resumeLastModified.Length > 0)
                {
                    extra["If-Range"] = paramsValue.resumeLastModified;
                }
            }
            List<KeyValuePair<string, string>> requestHeaders =
                RequestHeaderLines(headers, current, extra, "");
            DlResponse response = null;
            try
            {
                response = OpenResponse(paramsValue, current, "GET", requestHeaders, runtime);
                int status = response.status;
                List<Dictionary<string, object>> responseHeaders = response.headers;
                Dictionary<string, object> meta = response.meta;
                UpdateBasicResponseState(task, current, status, responseHeaders);
                if (paramsValue.proxyUri != null && status == 407)
                {
                    throw Fail("proxy_connect_failed", "HTTP proxy returned 407");
                }
                string location = StringField(meta, "location");
                if (paramsValue.followRedirects && IsRedirectStatus(status) && location.Length > 0)
                {
                    if (redirectCount >= paramsValue.maxRedirects)
                    {
                        throw Fail("redirect_limit_exceeded", "redirect limit exceeded");
                    }
                    Dictionary<string, object> redirect = Map();
                    redirect["url"] = current.AbsoluteUri;
                    redirect["status_code"] = status;
                    redirect["location"] = location;
                    lock (task)
                    {
                        List<Dictionary<string, object>> redirects =
                            task["redirects"] as List<Dictionary<string, object>>;
                        if (redirects == null)
                        {
                            redirects = new List<Dictionary<string, object>>();
                            task["redirects"] = redirects;
                        }
                        redirects.Add(redirect);
                    }
                    Uri next = ResolveRedirect(current, location);
                    string nextOrigin = OriginOf(next);
                    if (nextOrigin != currentOrigin) headers = StripSensitiveHeaders(headers);
                    current = next;
                    currentOrigin = nextOrigin;
                    redirectCount++;
                    CloseResponse(response);
                    response = null;
                    Dictionary<string, object> eventData = Map();
                    eventData["status_code"] = status.ToString(CultureInfo.InvariantCulture);
                    eventData["location"] = next.AbsoluteUri;
                    AddEvent(task, "info", "redirect", "Following redirect", eventData);
                    continue;
                }
                if (IsRedirectStatus(status))
                {
                    throw Fail("http_status_error", "HTTP redirect returned without following");
                }
                if (existingOffset > 0L)
                {
                    ValidateResumeResponse(paramsValue, task, status, meta, existingOffset);
                    UpdateValidatorState(task, meta, true);
                }
                else
                {
                    ValidateFreshResponse(paramsValue, task, status, meta);
                    UpdateValidatorState(task, meta, false);
                }
                if (PathExistsNoFollow(partPath))
                {
                    if (IsSymbolicLink(partPath) || !File.Exists(partPath))
                    {
                        throw Fail("invalid_path", "part path is not a regular file");
                    }
                }
                FileStream fileOut;
                try
                {
                    if (existingOffset > 0L && !restart)
                    {
                        fileOut = new FileStream(partPath, FileMode.Open, FileAccess.Write, FileShare.None);
                        if (fileOut.Length != existingOffset)
                        {
                            fileOut.Close();
                            throw Fail("io_error", "part file changed before resume");
                        }
                        fileOut.Seek(existingOffset, SeekOrigin.Begin);
                    }
                    else
                    {
                        fileOut = new FileStream(partPath, FileMode.Create, FileAccess.Write, FileShare.None);
                    }
                }
                catch (DlException)
                {
                    throw;
                }
                catch (Exception err)
                {
                    throw Fail("io_error", ErrorMessageOf(err));
                }
                lock (task)
                {
                    task["part_path"] = partPath;
                    if (StringField(task, "started_at").Length == 0) task["started_at"] = UtcNowISO();
                }
                long started = DateTime.UtcNow.Ticks;
                long deadlineTicks = sliceMode
                    ? started + TimeSpan.FromMilliseconds(paramsValue.sliceMS).Ticks
                    : long.MaxValue;
                DlStreamResult streamResult;
                try
                {
                    streamResult = StreamBody(response, paramsValue, task, fileOut, existingOffset,
                        deadlineTicks, sliceMode, runtime);
                    FlushToDisk(fileOut);
                }
                finally
                {
                    try { fileOut.Close(); } catch (Exception) { }
                    CloseResponse(response);
                    response = null;
                }
                if (streamResult.bodyErrorCode.Length > 0)
                {
                    throw Fail(streamResult.bodyErrorCode, streamResult.bodyErrorMessage);
                }
                if (streamResult.pauseReason == "max_bytes_exceeded")
                {
                    throw Fail("max_bytes_exceeded", "download exceeded max_bytes");
                }
                if (streamResult.pauseReason == "slice")
                {
                    RecordSliceProgress(task, existingOffset + streamResult.written);
                    DlResult paused = new DlResult();
                    paused.task = task;
                    paused.terminal = false;
                    return paused;
                }
                long finalSize = existingOffset + streamResult.written;
                bool totalKnown;
                long totalBytes;
                lock (task)
                {
                    task["bytes_downloaded"] = finalSize;
                    task["next_offset"] = finalSize;
                    totalKnown = Convert.ToBoolean(task["total_bytes_known"], CultureInfo.InvariantCulture);
                    totalBytes = ParseLongValue(task["total_bytes"]);
                }
                if (totalKnown && totalBytes >= 0L && finalSize != totalBytes)
                {
                    throw Fail("network_error", "downloaded size does not match expected total size");
                }
                string sha = HashFile(partPath);
                if (runtime != null && runtime.closeRequested)
                {
                    throw Fail("interrupted", "download interrupted by plugin unload");
                }
                if (runtime != null && runtime.cancelRequested)
                {
                    try { UnlinkPart(destCtx); } catch (Exception) { }
                    throw Fail("canceled", "download canceled");
                }
                lock (task)
                {
                    task["sha256"] = sha;
                }
                string expectedSha = paramsValue.expectedSHA256;
                if (expectedSha.Length > 0 && !string.Equals(expectedSha, sha, StringComparison.OrdinalIgnoreCase))
                {
                    lock (task)
                    {
                        task["checksum_verified"] = false;
                        task["can_retry"] = true;
                    }
                    throw Fail("checksum_mismatch", "SHA-256 mismatch: expected " + expectedSha + ", got " + sha);
                }
                lock (task)
                {
                    task["checksum_verified"] = expectedSha.Length > 0;
                }
                if (PathExistsNoFollow(destPath))
                {
                    if (IsSymbolicLink(destPath) || !File.Exists(destPath))
                    {
                        throw Fail("invalid_path", "destination path changed to a non-regular file");
                    }
                    if (!paramsValue.overwrite)
                    {
                        throw Fail("already_exists", "destination file appeared during download");
                    }
                }
                AtomicReplace(partPath, destPath, paramsValue.overwrite);
                MarkCompleted(task, current, finalSize);
                DlResult completed = new DlResult();
                completed.task = task;
                completed.terminal = true;
                return completed;
            }
            finally
            {
                if (response != null) CloseResponse(response);
            }
        }
    }

    private static DlResult BuildResult(Dictionary<string, object> task, bool failed,
        string code, string message)
    {
        DlResult result = new DlResult();
        result.task = task;
        result.failed = failed;
        result.code = code ?? "";
        result.message = message ?? "";
        result.ok = !failed;
        return result;
    }

    private void ExecuteBackgroundTask(string taskID)
    {
        Dictionary<string, object> task = TaskById(taskID);
        DlRuntime runtime = GetRuntime(taskID);
        if (task == null || runtime == null) return;
        DlParams paramsValue = runtime.parameters;
        DlDestCtx destCtx = runtime.destCtx;
        if (paramsValue == null || destCtx == null)
        {
            RemoveRuntime(taskID, runtime);
            return;
        }
        try
        {
            DlResult result = FetchToPart(paramsValue, task, destCtx);
            if (runtime.closeRequested) return;
            if (runtime.cancelRequested)
            {
                FinalizeCanceled(task, destCtx, true);
                return;
            }
            if (!result.terminal)
            {
                SetError(task, "io_error", "background task unexpectedly paused");
            }
        }
        catch (Exception err)
        {
            if (runtime.closeRequested) return;
            if (runtime.cancelRequested)
            {
                FinalizeCanceled(task, destCtx, true);
                return;
            }
            SetError(task, ErrorCodeOf(err), ErrorMessageOf(err));
        }
        finally
        {
            RemoveRuntime(taskID, runtime);
        }
    }

    private void StartBackgroundTask(Dictionary<string, object> task, DlDestCtx destCtx, DlRuntime runtime)
    {
        string now = UtcNowISO();
        string taskID = StringField(task, "id");
        lock (task)
        {
            task["status"] = "running";
            if (StringField(task, "started_at").Length == 0) task["started_at"] = now;
            task["updated_at"] = now;
        }
        Dictionary<string, object> request = task["request"] as Dictionary<string, object>;
        Dictionary<string, object> eventData = Map();
        eventData["url"] = request == null ? "" : StringField(request, "url");
        eventData["dest_path"] = destCtx.destPath;
        AddEvent(task, "info", "start", "Download started", eventData);
        try
        {
            Thread thread = new Thread(delegate() { ExecuteBackgroundTask(taskID); });
            thread.Name = taskID;
            thread.IsBackground = true;
            thread.Start();
        }
        catch (Exception err)
        {
            lock (taskLock)
            {
                Dictionary<string, object> currentTask;
                if (tasks.TryGetValue(taskID, out currentTask) && object.ReferenceEquals(currentTask, task))
                {
                    tasks.Remove(taskID);
                }
                DlRuntime currentRuntime;
                if (runtimes.TryGetValue(taskID, out currentRuntime) && object.ReferenceEquals(currentRuntime, runtime))
                {
                    runtimes.Remove(taskID);
                }
            }
            throw Fail("io_error", "failed to start download thread: " + ErrorMessageOf(err));
        }
    }

    private DlResult RunStart(DlParams paramsValue)
    {
        string taskID = paramsValue.taskID;
        if (taskID.Length == 0)
        {
            taskID = GenerateTaskID();
            paramsValue.taskID = taskID;
        }
        ValidateTaskID(taskID);
        bool chunked = paramsValue.chunked;
        string mode = chunked ? "chunked" : "background";
        Dictionary<string, object> existing = TaskById(taskID);
        if (existing != null && IsActiveStatus(TaskStatus(existing)))
        {
            throw Fail("task_in_progress", "task is already active: " + taskID);
        }
        if (!chunked && existing == null && ActiveTaskCount() >= MaxActiveTasks)
        {
            throw Fail("too_many_tasks", "maximum active task count reached");
        }
        DlDestCtx destCtx = DestinationContext(paramsValue, true);
        if (chunked) return RunChunkedStart(paramsValue, taskID, destCtx);
        Dictionary<string, object> task = NewTask(paramsValue, mode, taskID);
        task["part_path"] = destCtx.partPath;
        DlRuntime runtime = new DlRuntime();
        runtime.parameters = paramsValue;
        runtime.destCtx = destCtx;
        runtime.task = task;
        lock (taskLock)
        {
            Dictionary<string, object> current;
            if (tasks.TryGetValue(taskID, out current) && IsActiveStatus(TaskStatus(current)))
            {
                throw Fail("task_in_progress", "task is already active: " + taskID);
            }
            tasks[taskID] = task;
            runtimes[taskID] = runtime;
        }
        StartBackgroundTask(task, destCtx, runtime);
        return BuildResult(task, false, "", "");
    }

    private DlResult RunChunkedStart(DlParams paramsValue, string taskID, DlDestCtx destCtx)
    {
        Dictionary<string, object> task = NewTask(paramsValue, "chunked", taskID);
        task["part_path"] = destCtx.partPath;
        task["part_exists"] = false;
        string now = UtcNowISO();
        lock (task)
        {
            task["status"] = "running";
            task["started_at"] = now;
            task["updated_at"] = now;
        }
        if (!paramsValue.restart && paramsValue.resume && PathExistsNoFollow(destCtx.partPath))
        {
            if (IsSymbolicLink(destCtx.partPath) || !File.Exists(destCtx.partPath))
            {
                throw Fail("invalid_path", "part path is not a regular file");
            }
            long bytes = new FileInfo(destCtx.partPath).Length;
            lock (task)
            {
                task["bytes_downloaded"] = bytes;
                task["next_offset"] = bytes;
                task["part_exists"] = true;
            }
        }
        DlRuntime runtime = new DlRuntime();
        runtime.parameters = paramsValue;
        runtime.destCtx = destCtx;
        runtime.task = task;
        lock (taskLock)
        {
            tasks[taskID] = task;
            runtimes[taskID] = runtime;
        }
        try
        {
            DlResult result = FetchToPart(paramsValue, task, destCtx);
            if (runtime.closeRequested) return BuildResult(task, false, "", "");
            if (runtime.cancelRequested)
            {
                FinalizeCanceled(task, destCtx, true);
                return BuildResult(task, true, "canceled", "download canceled");
            }
            if (!result.terminal)
            {
                lock (task)
                {
                    if (StringField(task, "status") != "completed")
                    {
                        task["status"] = "running";
                        task["slice_completed"] = true;
                    }
                    task["updated_at"] = UtcNowISO();
                }
                lock (taskLock)
                {
                    Dictionary<string, object> current;
                    if (tasks.TryGetValue(taskID, out current) && object.ReferenceEquals(current, task))
                    {
                        tasks.Remove(taskID);
                    }
                }
                return BuildResult(task, false, "", "");
            }
            PruneTerminalTasks();
            return BuildResult(task, false, "", "");
        }
        catch (Exception err)
        {
            if (runtime.closeRequested) return BuildResult(task, false, "", "");
            if (runtime.cancelRequested)
            {
                FinalizeCanceled(task, destCtx, true);
                return BuildResult(task, true, "canceled", "download canceled");
            }
            string code = ErrorCodeOf(err);
            string message = ErrorMessageOf(err);
            SetError(task, code, message);
            return BuildResult(task, true, code, message);
        }
        finally
        {
            RemoveRuntime(taskID, runtime);
        }
    }

    private void FinalizeCanceled(Dictionary<string, object> task, DlDestCtx destCtx, bool deletePart)
    {
        string now = UtcNowISO();
        lock (task)
        {
            task["status"] = "canceled";
            task["error_code"] = "canceled";
            task["error_message"] = "download canceled";
            task["finished_at"] = now;
            task["updated_at"] = now;
            task["can_retry"] = true;
            task["speed_bytes_per_sec"] = 0L;
        }
        AddEvent(task, "info", "cancel", "Download canceled", null);
        if (deletePart)
        {
            try { UnlinkPart(destCtx); } catch (Exception) { }
        }
        PruneTerminalTasks();
    }

    private Dictionary<string, object> RunCancel(DlParams paramsValue)
    {
        string taskID = paramsValue.taskID;
        if (paramsValue.chunked)
        {
            DlDestCtx destCtx = DestinationContext(paramsValue, false);
            Dictionary<string, object> task = TaskById(taskID);
            DlRuntime chunkRuntime = GetRuntime(taskID);
            if (task != null && IsActiveStatus(TaskStatus(task)) && chunkRuntime != null)
            {
                lock (task)
                {
                    task["status"] = "canceling";
                    task["updated_at"] = UtcNowISO();
                }
                chunkRuntime.cancelRequested = true;
                CloseRuntimeTransport(chunkRuntime);
                return task;
            }
            UnlinkPart(destCtx);
            lock (taskLock)
            {
                tasks.Remove(taskID);
                runtimes.Remove(taskID);
            }
            Dictionary<string, object> state = NewTask(paramsValue, "chunked", taskID);
            string now = UtcNowISO();
            lock (state)
            {
                state["status"] = "canceled";
                state["error_code"] = "canceled";
                state["error_message"] = "download canceled";
                state["finished_at"] = now;
                state["updated_at"] = now;
            }
            return state;
        }
        Dictionary<string, object> activeTask = TaskById(taskID);
        if (activeTask == null || !IsActiveStatus(TaskStatus(activeTask)))
        {
            throw Fail("task_not_found", "active task not found: " + taskID);
        }
        Dictionary<string, object> request = activeTask["request"] as Dictionary<string, object>;
        string activeDest = request == null ? "" : StringField(request, "dest_path");
        string requestedDest = paramsValue.destPath;
        if (activeDest != requestedDest)
        {
            string activeCanonical = PathExistsNoFollow(activeDest) ? CanonicalAllowMissing(activeDest) : activeDest;
            string requestedCanonical = CanonicalAllowMissing(requestedDest);
            if (ComparablePath(activeCanonical) != ComparablePath(requestedCanonical)
                && ComparablePath(activeDest) != ComparablePath(requestedDest))
            {
                throw Fail("invalid_argument", "dest_path does not match the task destination");
            }
        }
        DlRuntime runtime = GetRuntime(taskID);
        lock (activeTask)
        {
            activeTask["status"] = "canceling";
            activeTask["updated_at"] = UtcNowISO();
        }
        if (runtime != null)
        {
            runtime.cancelRequested = true;
            CloseRuntimeTransport(runtime);
        }
        else
        {
            FinalizeCanceled(activeTask, DestinationContext(paramsValue, false), true);
        }
        return activeTask;
    }

    private Dictionary<string, object> ProbeAttempt(DlParams paramsValue, string method,
        Dictionary<string, string> rangeExtra)
    {
        Uri current = ValidateURL(paramsValue.url);
        string currentOrigin = OriginOf(current);
        List<Dictionary<string, object>> headers = CopyHeaderList(paramsValue.headers);
        List<Dictionary<string, object>> redirects = new List<Dictionary<string, object>>();
        int redirectCount = 0;
        while (true)
        {
            Dictionary<string, string> extra = new Dictionary<string, string>(StringComparer.Ordinal);
            if (rangeExtra != null)
            {
                foreach (KeyValuePair<string, string> pair in rangeExtra) extra[pair.Key] = pair.Value;
            }
            List<KeyValuePair<string, string>> requestHeaders =
                RequestHeaderLines(headers, current, extra, "");
            DlResponse response = null;
            try
            {
                response = OpenResponse(paramsValue, current, method, requestHeaders, null);
                int status = response.status;
                List<Dictionary<string, object>> responseHeaders = response.headers;
                Dictionary<string, object> meta = response.meta;
                string location = StringField(meta, "location");
                if (paramsValue.followRedirects && IsRedirectStatus(status) && location.Length > 0)
                {
                    if (redirectCount >= paramsValue.maxRedirects)
                    {
                        throw Fail("redirect_limit_exceeded", "redirect limit exceeded");
                    }
                    Dictionary<string, object> redirect = Map();
                    redirect["url"] = current.AbsoluteUri;
                    redirect["status_code"] = status;
                    redirect["location"] = location;
                    redirects.Add(redirect);
                    Uri next = ResolveRedirect(current, location);
                    string nextOrigin = OriginOf(next);
                    if (nextOrigin != currentOrigin) headers = StripSensitiveHeaders(headers);
                    current = next;
                    currentOrigin = nextOrigin;
                    redirectCount++;
                    continue;
                }
                Dictionary<string, object> result = Map();
                result["statusCode"] = status;
                result["finalURL"] = current.AbsoluteUri;
                result["meta"] = meta;
                result["redirects"] = redirects;
                result["method"] = method;
                if (paramsValue.proxyUri != null && status == 407)
                {
                    result["errorCode"] = "proxy_connect_failed";
                    result["errorMessage"] = "HTTP proxy returned 407";
                    result["filenameHint"] = "";
                    return result;
                }
                if (status < 200 || status >= 300)
                {
                    result["errorCode"] = "http_status_error";
                    result["errorMessage"] = "HTTP status " + status.ToString(CultureInfo.InvariantCulture);
                    result["filenameHint"] = "";
                    return result;
                }
                result["errorCode"] = "";
                result["errorMessage"] = "";
                result["filenameHint"] = FilenameHint(current, responseHeaders);
                return result;
            }
            finally
            {
                if (response != null) CloseResponse(response);
            }
        }
    }

    private Dictionary<string, object> RunProbe(DlParams paramsValue)
    {
        long startedTicks = DateTime.UtcNow.Ticks;
        try
        {
            Dictionary<string, object> result = ProbeAttempt(paramsValue, "HEAD", null);
            int status = Convert.ToInt32(result["statusCode"], CultureInfo.InvariantCulture);
            string errorCode = StringField(result, "errorCode");
            if (errorCode == "http_status_error" && (status == 405 || status == 501))
            {
                Dictionary<string, string> rangeExtra = new Dictionary<string, string>(StringComparer.Ordinal);
                rangeExtra["Range"] = "bytes=0-0";
                result = ProbeAttempt(paramsValue, "GET", rangeExtra);
                status = Convert.ToInt32(result["statusCode"], CultureInfo.InvariantCulture);
                errorCode = StringField(result, "errorCode");
            }
            Dictionary<string, object> meta = result["meta"] as Dictionary<string, object>;
            List<Dictionary<string, object>> redirects =
                result["redirects"] as List<Dictionary<string, object>>;
            if (redirects == null) redirects = new List<Dictionary<string, object>>();
            Dictionary<string, object> fields = EmptyResponseFields();
            if (errorCode.Length > 0)
            {
                fields["ok"] = "0";
                fields["error_code"] = errorCode;
                fields["error_message"] = StringField(result, "errorMessage");
                fields["http_status"] = status.ToString(CultureInfo.InvariantCulture);
                fields["final_url"] = StringField(result, "finalURL");
                fields["headers_json"] = ToJSON(meta == null
                    ? (object)new List<Dictionary<string, object>>() : meta["headers"]);
                fields["redirects_json"] = ToJSON(redirects);
                fields["events_json"] = "[]";
                fields["content_length"] = meta == null ? "0" : NumField(meta, "contentLength", "0");
                fields["accept_ranges"] = meta == null ? "0" : FlagField(meta, "acceptRanges");
                fields["etag"] = meta == null ? "" : StringField(meta, "etag");
                fields["last_modified"] = meta == null ? "" : StringField(meta, "lastModified");
                fields["filename_hint"] = "";
                return fields;
            }
            List<object> events = new List<object>();
            Dictionary<string, object> eventData = Map();
            eventData["method"] = StringField(result, "method");
            eventData["duration_ms"] = ((DateTime.UtcNow.Ticks - startedTicks)
                / TimeSpan.TicksPerMillisecond).ToString(CultureInfo.InvariantCulture);
            events.Add(MakeEvent("info", "probe", "Probe completed", eventData));
            fields["ok"] = "1";
            fields["error_code"] = "";
            fields["error_message"] = "";
            fields["status"] = "completed";
            fields["http_status"] = status.ToString(CultureInfo.InvariantCulture);
            fields["final_url"] = StringField(result, "finalURL");
            fields["content_length"] = meta == null ? "0" : NumField(meta, "contentLength", "0");
            fields["accept_ranges"] = meta == null ? "0" : FlagField(meta, "acceptRanges");
            fields["etag"] = meta == null ? "" : StringField(meta, "etag");
            fields["last_modified"] = meta == null ? "" : StringField(meta, "lastModified");
            fields["filename_hint"] = StringField(result, "filenameHint");
            fields["headers_json"] = ToJSON(meta == null
                ? (object)new List<Dictionary<string, object>>() : meta["headers"]);
            fields["redirects_json"] = ToJSON(redirects);
            fields["events_json"] = ToJSON(events);
            return fields;
        }
        catch (Exception err)
        {
            string code = ErrorCodeOf(err);
            string message = ErrorMessageOf(err);
            Dictionary<string, object> fields = EmptyResponseFields();
            fields["ok"] = "0";
            fields["error_code"] = code;
            fields["error_message"] = message;
            List<object> events = new List<object>();
            Dictionary<string, object> eventData = Map();
            eventData["error_code"] = code;
            events.Add(MakeEvent("error", "probe", message, eventData));
            fields["events_json"] = ToJSON(events);
            fields["filename_hint"] = "";
            return fields;
        }
    }
}
