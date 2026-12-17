using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Security;
using System.Reflection;
using System.Security.Cryptography.X509Certificates;
using System.Text;

/// <summary>
/// NoOne HTTP Repeater Plugin (net.http_repeater v1.0.0) for .NET Framework 3.5+ / Mono / .NET 6-9.
/// Zero external dependencies; targets C# 3.0 / CLR 2.0.
/// </summary>
public sealed class NoOnePlugin
{
    private const int DefTimeoutMs = 10000;
    private const int MinTimeoutMs = 500;
    private const int MaxTimeoutMs = 25000;
    private const int DefMaxBody = 2097152;
    private const int MaxMaxBody = 4194304;
    private static readonly object TlsLock = new object();

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOut = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOut != null)
        {
            RunRequest(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            RunRequest(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x48525054; }

    private static bool AcceptAllCerts(object sender, X509Certificate cert, X509Chain chain, SslPolicyErrors errors)
    {
        return true;
    }

    private static void RunRequest(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string method = ArgStr(args, "m", "GET").Trim().ToUpperInvariant();
        if (!IsValidMethod(method))
        {
            SetErr(objOut, binOut, "invalid_method", "unsupported HTTP method: " + method);
            return;
        }
        string rawUrl = ArgStr(args, "u", "").Trim();
        if (rawUrl.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_url", "url is required");
            return;
        }
        Uri uri;
        if (!Uri.TryCreate(rawUrl, UriKind.Absolute, out uri) ||
            (uri.Scheme != Uri.UriSchemeHttp && uri.Scheme != Uri.UriSchemeHttps))
        {
            SetErr(objOut, binOut, "invalid_url", "valid http/https URL is required");
            return;
        }

        int timeoutMs = Clamp(ArgInt(args, "t", DefTimeoutMs), MinTimeoutMs, MaxTimeoutMs);
        bool followRedirects = ArgStr(args, "r", "0").Trim() == "1";
        bool insecureTls = ArgStr(args, "k", "1").Trim() != "0";
        int maxBody = Clamp(ArgInt(args, "mx", DefMaxBody), 1024, MaxMaxBody);
        List<KeyValuePair<string, string>> reqHeaders = ParseHeaders(ArgStr(args, "h", ""));
        byte[] reqBody = ArgBytes(args, "b");

        HttpWebResponse response = null;
        try
        {
            HttpWebRequest req = (HttpWebRequest)WebRequest.Create(uri);
            req.Method = method;
            req.Timeout = timeoutMs;
            req.ReadWriteTimeout = timeoutMs;
            req.AllowAutoRedirect = followRedirects;
            req.MaximumAutomaticRedirections = 10;
            req.AutomaticDecompression = DecompressionMethods.None;
            req.KeepAlive = false;

            string headerErr = ApplyHeaders(req, reqHeaders);
            if (headerErr != null)
            {
                SetErr(objOut, binOut, "invalid_header", headerErr);
                return;
            }

            if (reqBody.Length > 0 || method == "POST" || method == "PUT" || method == "PATCH")
            {
                req.ContentLength = reqBody.Length;
                if (reqBody.Length > 0)
                {
                    using (Stream rs = req.GetRequestStream())
                    {
                        rs.Write(reqBody, 0, reqBody.Length);
                    }
                }
            }

            if (insecureTls && uri.Scheme == Uri.UriSchemeHttps)
            {
                lock (TlsLock)
                {
                    RemoteCertificateValidationCallback prev = ServicePointManager.ServerCertificateValidationCallback;
                    ServicePointManager.ServerCertificateValidationCallback = AcceptAllCerts;
                    try
                    {
                        response = ExecuteRequest(req);
                    }
                    finally
                    {
                        ServicePointManager.ServerCertificateValidationCallback = prev;
                    }
                }
            }
            else
            {
                response = ExecuteRequest(req);
            }

            int statusCode = (int)response.StatusCode;
            if (statusCode < 100 || statusCode > 599)
            {
                SetErr(objOut, binOut, "decode_failed", "invalid HTTP status code: " + statusCode.ToString(CultureInfo.InvariantCulture));
                return;
            }
            string statusText = response.StatusDescription ?? "";
            string protoVer = "HTTP/" + response.ProtocolVersion.ToString();
            string finalUrl = response.ResponseUri != null ? response.ResponseUri.AbsoluteUri : rawUrl;

            StringBuilder rh = new StringBuilder(512);
            if (response.Headers != null)
            {
                string[] keys = response.Headers.AllKeys;
                for (int i = 0; i < keys.Length; i++)
                {
                    string key = keys[i];
                    string[] vals = response.Headers.GetValues(key);
                    if (vals == null) continue;
                    for (int j = 0; j < vals.Length; j++)
                    {
                        rh.Append(key).Append(": ").Append(vals[j]).Append("\r\n");
                    }
                }
            }

            bool truncated = false;
            byte[] respBody = new byte[0];
            if (method != "HEAD" && statusCode != 204 && statusCode != 304)
            {
                using (Stream respStream = response.GetResponseStream())
                {
                    if (respStream != null)
                    {
                        respBody = ReadCapped(respStream, maxBody, out truncated);
                    }
                }
                if (!truncated && response.ContentLength > 0 && respBody.Length < response.ContentLength)
                {
                    SetErr(objOut, binOut, "decode_failed", "unexpected EOF reading response body");
                    return;
                }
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

            PutStr(objOut, binOut, "ok", "1");
            PutStr(objOut, binOut, "sc", statusCode.ToString(CultureInfo.InvariantCulture));
            PutStr(objOut, binOut, "st", statusText);
            PutStr(objOut, binOut, "pv", protoVer);
            PutStr(objOut, binOut, "rh", rh.ToString());
            PutBytes(objOut, binOut, "rb", wireBody);
            PutStr(objOut, binOut, "z", zipFlag);
            PutStr(objOut, binOut, "sz", origSize.ToString(CultureInfo.InvariantCulture));
            PutStr(objOut, binOut, "tr", truncated ? "1" : "0");
            PutStr(objOut, binOut, "ms", sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture));
            PutStr(objOut, binOut, "b", "httpwebrequest");
            PutStr(objOut, binOut, "fu", finalUrl);
        }
        catch (WebException wex)
        {
            string code = wex.Status == WebExceptionStatus.Timeout ? "timeout"
                : (wex.Status == WebExceptionStatus.TrustFailure || wex.Status == WebExceptionStatus.SecureChannelFailure ? "tls_failed" : "request_failed");
            SetErr(objOut, binOut, code, wex.Message);
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "request_failed", ex.GetType().Name + ": " + ex.Message);
        }
        finally
        {
            if (response != null)
            {
                try { response.Close(); } catch { }
            }
        }
    }

    private static HttpWebResponse ExecuteRequest(HttpWebRequest req)
    {
        try
        {
            return (HttpWebResponse)req.GetResponse();
        }
        catch (WebException wex)
        {
            HttpWebResponse errResp = wex.Response as HttpWebResponse;
            if (errResp != null) return errResp;
            throw;
        }
    }

    private static string ApplyHeaders(HttpWebRequest req, List<KeyValuePair<string, string>> headers)
    {
        for (int i = 0; i < headers.Count; i++)
        {
            string k = headers[i].Key;
            string v = headers[i].Value;
            string lk = k.ToLowerInvariant();
            if (lk == "content-length" || lk == "connection")
            {
                continue;
            }
            try
            {
                if (lk == "accept") req.Accept = v;
                else if (lk == "content-type") req.ContentType = v;
                else if (lk == "user-agent") req.UserAgent = v;
                else if (lk == "referer") req.Referer = v;
                else if (lk == "expect") req.Expect = v;
                else if (lk == "transfer-encoding") req.TransferEncoding = v;
                else if (lk == "host")
                {
                    PropertyInfo pi = typeof(HttpWebRequest).GetProperty("Host");
                    if (pi == null || !pi.CanWrite)
                    {
                        return "Host header is not supported by this .NET HttpWebRequest runtime";
                    }
                    pi.SetValue(req, v, null);
                }
                else if (lk == "if-modified-since")
                {
                    DateTime dt;
                    if (!DateTime.TryParse(v, CultureInfo.InvariantCulture, DateTimeStyles.AssumeUniversal, out dt))
                    {
                        return "invalid If-Modified-Since header value: " + v;
                    }
                    req.IfModifiedSince = dt;
                }
                else if (lk == "date")
                {
                    PropertyInfo pi = typeof(HttpWebRequest).GetProperty("Date");
                    if (pi == null || !pi.CanWrite)
                    {
                        return "Date header is not supported by this .NET HttpWebRequest runtime";
                    }
                    DateTime dt;
                    if (!DateTime.TryParse(v, CultureInfo.InvariantCulture, DateTimeStyles.AssumeUniversal, out dt))
                    {
                        return "invalid Date header value: " + v;
                    }
                    pi.SetValue(req, dt, null);
                }
                else
                {
                    req.Headers.Add(k, v);
                }
            }
            catch (TargetInvocationException tie)
            {
                string msg = tie.InnerException != null ? tie.InnerException.Message : tie.Message;
                return "failed to set header " + k + ": " + msg;
            }
            catch (Exception ex)
            {
                return "failed to set header " + k + ": " + ex.Message;
            }
        }
        return null;
    }

    private static byte[] ReadCapped(Stream s, int maxBody, out bool truncated)
    {
        truncated = false;
        MemoryStream ms = new MemoryStream();
        byte[] buf = new byte[8192];
        int total = 0;
        int n;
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
            using (MemoryStream ms = new MemoryStream())
            {
                using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
                {
                    gz.Write(src, 0, src.Length);
                }
                return ms.ToArray();
            }
        }
        catch
        {
            return null;
        }
    }

    private static List<KeyValuePair<string, string>> ParseHeaders(string raw)
    {
        List<KeyValuePair<string, string>> list = new List<KeyValuePair<string, string>>();
        if (string.IsNullOrEmpty(raw)) return list;
        string[] lines = raw.Split(new char[] { '\n' });
        for (int i = 0; i < lines.Length; i++)
        {
            string line = lines[i].TrimEnd('\r');
            int colon = line.IndexOf(':');
            if (colon <= 0) continue;
            string k = line.Substring(0, colon).Trim();
            string v = line.Substring(colon + 1).Trim();
            if (k.Length > 0) list.Add(new KeyValuePair<string, string>(k, v));
        }
        return list;
    }

    private static bool IsValidMethod(string m)
    {
        return m == "GET" || m == "POST" || m == "PUT" || m == "DELETE"
            || m == "PATCH" || m == "HEAD" || m == "OPTIONS";
    }

    private static int Clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static Dictionary<string, byte[]> ToBytesMap(Dictionary<string, object> src)
    {
        Dictionary<string, byte[]> dst = new Dictionary<string, byte[]>(src.Count, StringComparer.Ordinal);
        foreach (KeyValuePair<string, object> kv in src)
        {
            if (kv.Value == null) continue;
            byte[] b = kv.Value as byte[];
            if (b != null) dst[kv.Key] = b;
            else dst[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture));
        }
        return dst;
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        byte[] b;
        if (args.TryGetValue(key, out b) && b != null && b.Length > 0)
        {
            return Encoding.UTF8.GetString(b);
        }
        return def;
    }

    private static byte[] ArgBytes(Dictionary<string, byte[]> args, string key)
    {
        byte[] b;
        if (args.TryGetValue(key, out b) && b != null) return b;
        return new byte[0];
    }

    private static int ArgInt(Dictionary<string, byte[]> args, string key, int def)
    {
        string s = ArgStr(args, key, "").Trim();
        int v;
        return (s.Length > 0 && int.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) ? v : def;
    }

    private static void PutStr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, string val)
    {
        if (objOut != null) objOut[key] = val;
        if (binOut != null) binOut[key] = Encoding.UTF8.GetBytes(val);
    }

    private static void PutBytes(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string key, byte[] val)
    {
        if (objOut != null) objOut[key] = val;
        if (binOut != null) binOut[key] = val;
    }

    private static void SetErr(Dictionary<string, object> objOut, Dictionary<string, byte[]> binOut, string code, string msg)
    {
        PutStr(objOut, binOut, "ok", "0");
        PutStr(objOut, binOut, "error_code", code);
        PutStr(objOut, binOut, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
    }
}
