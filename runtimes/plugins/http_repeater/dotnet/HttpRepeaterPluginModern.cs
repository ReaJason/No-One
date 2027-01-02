using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Http;
using System.Text;
using System.Threading;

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
            RunRequest(nestedArgs, nestedOut, false);
            return true;
        }
        if (ctx[1] is Dictionary<string, byte[]> legacyArgs && ctx[2] is Dictionary<string, byte[]> legacyOut)
        {
            RunRequest(legacyArgs, legacyOut, true);
            return true;
        }
        return false;
    }

    public override int GetHashCode() => 0x48525054;

    private static void RunRequest(IDictionary args, IDictionary outMap, bool bin)
    {
        long t0 = Environment.TickCount64;
        string method = ArgStr(args, "m", "GET").Trim().ToUpperInvariant();
        if (!IsValidMethod(method))
        {
            SetErr(outMap, bin, "invalid_method", "unsupported HTTP method: " + method);
            return;
        }
        string rawUrl = ArgStr(args, "u", "").Trim();
        if (rawUrl.Length == 0 || !Uri.TryCreate(rawUrl, UriKind.Absolute, out Uri uri) ||
            (uri.Scheme != Uri.UriSchemeHttp && uri.Scheme != Uri.UriSchemeHttps))
        {
            SetErr(outMap, bin, "invalid_url", "valid http/https URL is required");
            return;
        }

        int timeoutMs = Math.Clamp(ArgInt(args, "t", 10000), 500, 25000);
        bool followRedirects = ArgStr(args, "r", "0").Trim() == "1";
        bool insecureTls = ArgStr(args, "k", "1").Trim() != "0";
        int maxBody = Math.Clamp(ArgInt(args, "mx", 2097152), 1024, 4194304);
        List<KeyValuePair<string, string>> reqHeaders = ParseHeaders(ArgStr(args, "h", ""));
        byte[] reqBody = ArgBytes(args, "b");

        try
        {
            using SocketsHttpHandler handler = new SocketsHttpHandler
            {
                AllowAutoRedirect = followRedirects,
                MaxAutomaticRedirections = 10,
                AutomaticDecompression = DecompressionMethods.None,
                ConnectTimeout = TimeSpan.FromMilliseconds(Math.Min(timeoutMs, 10000)),
                UseCookies = false,
            };
            if (insecureTls)
            {
                handler.SslOptions.RemoteCertificateValidationCallback = (_, _, _, _) => true;
            }

            using HttpClient client = new HttpClient(handler) { Timeout = TimeSpan.FromMilliseconds(timeoutMs) };
            using HttpRequestMessage req = new HttpRequestMessage(new HttpMethod(method), uri);

            bool hasContent = reqBody.Length > 0 || method is "POST" or "PUT" or "PATCH";
            ByteArrayContent content = hasContent ? new ByteArrayContent(reqBody) : null;
            if (content != null) req.Content = content;

            foreach (KeyValuePair<string, string> kv in reqHeaders)
            {
                string lk = kv.Key.ToLowerInvariant();
                if (lk is "content-length" or "connection") continue;
                try
                {
                    if (lk == "host")
                    {
                        req.Headers.Host = kv.Value;
                        continue;
                    }
                    bool added = req.Headers.TryAddWithoutValidation(kv.Key, kv.Value);
                    if (!added && content != null)
                    {
                        added = content.Headers.TryAddWithoutValidation(kv.Key, kv.Value);
                    }
                    if (!added)
                    {
                        SetErr(outMap, bin, "invalid_header", "failed to set header: " + kv.Key);
                        return;
                    }
                }
                catch (Exception hex)
                {
                    SetErr(outMap, bin, "invalid_header", "failed to set header " + kv.Key + ": " + hex.Message);
                    return;
                }
            }

            using CancellationTokenSource cts = new CancellationTokenSource(timeoutMs);
            using HttpResponseMessage resp = client.SendAsync(req, HttpCompletionOption.ResponseHeadersRead, cts.Token).GetAwaiter().GetResult();

            int statusCode = (int)resp.StatusCode;
            if (statusCode < 100 || statusCode > 599)
            {
                SetErr(outMap, bin, "decode_failed", "invalid HTTP status code: " + statusCode.ToString(CultureInfo.InvariantCulture));
                return;
            }
            string statusText = resp.ReasonPhrase ?? "";
            string protoVer = "HTTP/" + resp.Version.ToString();
            string finalUrl = resp.RequestMessage?.RequestUri?.AbsoluteUri ?? rawUrl;

            StringBuilder rh = new StringBuilder(512);
            foreach (KeyValuePair<string, IEnumerable<string>> h in resp.Headers)
            {
                foreach (string v in h.Value)
                {
                    rh.Append(h.Key).Append(": ").Append(v).Append("\r\n");
                }
            }
            if (resp.Content != null)
            {
                foreach (KeyValuePair<string, IEnumerable<string>> h in resp.Content.Headers)
                {
                    foreach (string v in h.Value)
                    {
                        rh.Append(h.Key).Append(": ").Append(v).Append("\r\n");
                    }
                }
            }

            bool truncated = false;
            byte[] respBody = Array.Empty<byte>();
            if (method != "HEAD" && statusCode != 204 && statusCode != 304 && resp.Content != null)
            {
                using Stream rs = resp.Content.ReadAsStreamAsync(cts.Token).GetAwaiter().GetResult();
                respBody = ReadCapped(rs, maxBody, out truncated);
            }

            int origSize = respBody.Length;
            byte[] wireBody = respBody;
            string zipFlag = "";
            if (respBody.Length > 512)
            {
                byte[] gz = GzipBytes(respBody);
                if (gz != null && gz.Length < respBody.Length)
                {
                    wireBody = gz;
                    zipFlag = "g";
                }
            }

            PutStr(outMap, bin, "ok", "1");
            PutStr(outMap, bin, "sc", statusCode.ToString(CultureInfo.InvariantCulture));
            PutStr(outMap, bin, "st", statusText);
            PutStr(outMap, bin, "pv", protoVer);
            PutStr(outMap, bin, "rh", rh.ToString());
            PutBytes(outMap, bin, "rb", wireBody);
            PutStr(outMap, bin, "z", zipFlag);
            PutStr(outMap, bin, "sz", origSize.ToString(CultureInfo.InvariantCulture));
            PutStr(outMap, bin, "tr", truncated ? "1" : "0");
            PutStr(outMap, bin, "ms", (Environment.TickCount64 - t0).ToString(CultureInfo.InvariantCulture));
            PutStr(outMap, bin, "b", "httpclient_net8");
            PutStr(outMap, bin, "fu", finalUrl);
        }
        catch (OperationCanceledException)
        {
            SetErr(outMap, bin, "timeout", "request timed out");
        }
        catch (HttpRequestException hrex)
        {
            string msg = hrex.InnerException != null ? hrex.Message + ": " + hrex.InnerException.Message : hrex.Message;
            string code = (msg.Contains("SSL", StringComparison.OrdinalIgnoreCase) || msg.Contains("Authentication", StringComparison.OrdinalIgnoreCase))
                ? "tls_failed"
                : (hrex.HttpRequestError == HttpRequestError.InvalidResponse || hrex.HttpRequestError == HttpRequestError.ResponseEnded
                    ? "decode_failed"
                    : "request_failed");
            SetErr(outMap, bin, code, msg);
        }
        catch (HttpIOException hioex)
        {
            SetErr(outMap, bin, "decode_failed", hioex.Message);
        }
        catch (Exception ex)
        {
            string msg = ex.InnerException != null ? ex.Message + ": " + ex.InnerException.Message : ex.Message;
            string code = (msg.Contains("SSL", StringComparison.OrdinalIgnoreCase) || msg.Contains("Authentication", StringComparison.OrdinalIgnoreCase)) ? "tls_failed" : "request_failed";
            SetErr(outMap, bin, code, msg);
        }
    }

    private static byte[] ReadCapped(Stream s, int maxBody, out bool truncated)
    {
        truncated = false;
        using MemoryStream ms = new MemoryStream();
        byte[] buf = new byte[8192];
        int total = 0, n;
        while ((n = s.Read(buf, 0, buf.Length)) > 0)
        {
            if (total + n > maxBody)
            {
                int allow = maxBody - total;
                if (allow > 0) ms.Write(buf, 0, allow);
                truncated = true;
                break;
            }
            ms.Write(buf, 0, n);
            total += n;
        }
        return ms.ToArray();
    }

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using MemoryStream ms = new MemoryStream();
            using (GZipStream gz = new GZipStream(ms, CompressionLevel.Fastest, true))
            {
                gz.Write(src, 0, src.Length);
            }
            return ms.ToArray();
        }
        catch { return null; }
    }

    private static List<KeyValuePair<string, string>> ParseHeaders(string raw)
    {
        List<KeyValuePair<string, string>> list = new List<KeyValuePair<string, string>>();
        if (string.IsNullOrEmpty(raw)) return list;
        foreach (string rawLine in raw.Split('\n'))
        {
            string line = rawLine.TrimEnd('\r');
            int colon = line.IndexOf(':');
            if (colon <= 0) continue;
            string k = line.Substring(0, colon).Trim();
            string v = line.Substring(colon + 1).Trim();
            if (k.Length > 0) list.Add(new KeyValuePair<string, string>(k, v));
        }
        return list;
    }

    private static bool IsValidMethod(string m) =>
        m is "GET" or "POST" or "PUT" or "DELETE" or "PATCH" or "HEAD" or "OPTIONS";

    private static string ArgStr(IDictionary args, string key, string def)
    {
        if (!args.Contains(key) || args[key] == null) return def;
        object v = args[key];
        if (v is byte[] b) return b.Length > 0 ? Encoding.UTF8.GetString(b) : def;
        string s = Convert.ToString(v, CultureInfo.InvariantCulture);
        return string.IsNullOrEmpty(s) ? def : s;
    }

    private static byte[] ArgBytes(IDictionary args, string key)
    {
        if (!args.Contains(key) || args[key] == null) return Array.Empty<byte>();
        object v = args[key];
        if (v is byte[] b) return b;
        return Encoding.UTF8.GetBytes(Convert.ToString(v, CultureInfo.InvariantCulture) ?? "");
    }

    private static int ArgInt(IDictionary args, string key, int def) =>
        int.TryParse(ArgStr(args, key, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out int v) ? v : def;

    private static void PutStr(IDictionary outMap, bool bin, string key, string val) =>
        outMap[key] = bin ? (object)Encoding.UTF8.GetBytes(val) : val;

    private static void PutBytes(IDictionary outMap, bool bin, string key, byte[] val) =>
        outMap[key] = val;

    private static void SetErr(IDictionary outMap, bool bin, string code, string msg)
    {
        PutStr(outMap, bin, "ok", "0");
        PutStr(outMap, bin, "error_code", code);
        PutStr(outMap, bin, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
    }
}
