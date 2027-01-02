if (action === "close") { return true; }
if (action !== "exec") { return false; }

function argStr(k, d) { var v = ctx.getStr(k); return (v !== null && v.length > 0) ? v : d; }
function argInt(k, d) { var s = argStr(k, ""), n = parseInt(s, 10); return isFinite(n) ? n : d; }
function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }
function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function fail(code, msg) { ctx.put("ok", "0"); ctx.put("error_code", code); ctx.put("error_message", msg || code); return true; }

function strToUtf8BytesBounded(str, limit) {
    var out = [], i, c, truncated = false;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c < 0x80) {
            if (out.length + 1 > limit) { truncated = true; break; }
            out.push(c);
        } else if (c < 0x800) {
            if (out.length + 2 > limit) { truncated = true; break; }
            out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
        } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
            var c2 = str.charCodeAt(++i);
            var cp = 0x10000 + (((c & 0x3ff) << 10) | (c2 & 0x3ff));
            if (out.length + 4 > limit) { truncated = true; break; }
            out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
        } else {
            if (out.length + 3 > limit) { truncated = true; break; }
            out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
        }
    }
    return { bytes: out, truncated: truncated };
}

function strToUtf8Bytes(str) {
    return strToUtf8BytesBounded(str, 0x7fffffff).bytes;
}

function bytesToUtf8Str(arr) {
    var out = [], i = 0, n = arr.length, b0, b1, b2, b3, cp;
    while (i < n) {
        b0 = arr[i++] & 255;
        if (b0 < 0x80) {
            out.push(String.fromCharCode(b0));
        } else if ((b0 & 0xe0) === 0xc0 && i < n) {
            b1 = arr[i++] & 0x3f;
            out.push(String.fromCharCode(((b0 & 0x1f) << 6) | b1));
        } else if ((b0 & 0xf0) === 0xe0 && i + 1 < n) {
            b1 = arr[i++] & 0x3f; b2 = arr[i++] & 0x3f;
            out.push(String.fromCharCode(((b0 & 0x0f) << 12) | (b1 << 6) | b2));
        } else if ((b0 & 0xf8) === 0xf0 && i + 2 < n) {
            b1 = arr[i++] & 0x3f; b2 = arr[i++] & 0x3f; b3 = arr[i++] & 0x3f;
            cp = (((b0 & 0x07) << 18) | (b1 << 12) | (b2 << 6) | b3) - 0x10000;
            out.push(String.fromCharCode(0xd800 | (cp >> 10), 0xdc00 | (cp & 0x3ff)));
        } else {
            out.push(String.fromCharCode(b0));
        }
    }
    return out.join("");
}

var t0 = new Date().getTime();
var method = trimStr(argStr("m", "GET")).toUpperCase();
if (method !== "GET" && method !== "POST" && method !== "PUT" && method !== "DELETE" &&
    method !== "PATCH" && method !== "HEAD" && method !== "OPTIONS") {
    return fail("invalid_method", "unsupported HTTP method: " + method);
}
var rawUrl = trimStr(argStr("u", ""));
if (rawUrl.length === 0 || !(/^https?:\/\//i.test(rawUrl))) {
    return fail("invalid_url", "valid http/https URL is required");
}

var timeoutMs = clamp(argInt("t", 10000), 500, 25000);
var followRedirects = trimStr(argStr("r", "0")) === "1";
var insecureTls = trimStr(argStr("k", "1")) !== "0";
var maxBody = clamp(argInt("mx", 2097152), 1024, 4194304);

var rawHeaders = argStr("h", "");
var reqHeaders = [];
if (rawHeaders.length > 0) {
    var hLines = rawHeaders.split(/\r?\n/);
    for (var hi = 0; hi < hLines.length; hi++) {
        var ln = hLines[hi];
        var ci = ln.indexOf(":");
        if (ci <= 0) continue;
        var hk = trimStr(ln.substring(0, ci));
        var hv = trimStr(ln.substring(ci + 1));
        if (hk.length > 0 && hk.toLowerCase() !== "content-length") {
            reqHeaders.push([hk, hv]);
        }
    }
}

var bodyBytes = null;
var rawB = ctx.get("b");
if (rawB && rawB._bin === true && rawB.length > 0) {
    bodyBytes = rawB;
} else {
    var strB = argStr("b", "");
    if (strB.length > 0) bodyBytes = strToUtf8Bytes(strB);
}

var req = null, backend = "";
var progs = [["WinHttp.WinHttpRequest.5.1", "winhttp"], ["MSXML2.ServerXMLHTTP.6.0", "xmlhttp"], ["MSXML2.ServerXMLHTTP", "xmlhttp"]];
for (var pi = 0; pi < progs.length; pi++) {
    try {
        if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
            var cand = Server.CreateObject(progs[pi][0]);
            if (cand) { req = cand; backend = progs[pi][1]; break; }
        }
    } catch (e) {}
}
if (!req) return fail("com_unavailable", "WinHTTP/ServerXMLHTTP COM object unavailable");

try {
    var connMs = timeoutMs < 10000 ? timeoutMs : 10000;
    if (typeof req.SetTimeouts !== "undefined") req.SetTimeouts(connMs, connMs, timeoutMs, timeoutMs);
    else if (typeof req.setTimeouts !== "undefined") req.setTimeouts(connMs, connMs, timeoutMs, timeoutMs);

    if (backend === "winhttp") {
        var setWinOpt = function(r, k, v) {
            try {
                if (typeof r.setOption !== "undefined") { r.setOption(k, v); return; }
                (new Function("r", "k", "v", "r.Option(k) = v"))(r, k, v);
            } catch (oe) {}
        };
        if (insecureTls) setWinOpt(req, 4, 13056);
        setWinOpt(req, 6, followRedirects);
    } else {
        try { if (insecureTls && typeof req.setOption !== "undefined") req.setOption(2, 13056); } catch (so2) {}
    }

    if (typeof req.Open !== "undefined") req.Open(method, rawUrl, false);
    else req.open(method, rawUrl, false);

    for (var si = 0; si < reqHeaders.length; si++) {
        try {
            if (typeof req.SetRequestHeader !== "undefined") req.SetRequestHeader(reqHeaders[si][0], reqHeaders[si][1]);
            else if (typeof req.setRequestHeader !== "undefined") req.setRequestHeader(reqHeaders[si][0], reqHeaders[si][1]);
            else return fail("invalid_header", "SetRequestHeader unavailable for header " + reqHeaders[si][0]);
        } catch (she) {
            return fail("invalid_header", "failed to set header " + reqHeaders[si][0] + ": " + ((she && she.message) ? String(she.message) : String(she)));
        }
    }

    var sendPayload = null;
    if (bodyBytes && bodyBytes.length > 0) {
        sendPayload = bytesToUtf8Str(bodyBytes);
    }
    if (typeof req.Send !== "undefined") {
        if (sendPayload !== null) req.Send(sendPayload);
        else req.Send();
    } else {
        if (sendPayload !== null) req.send(sendPayload);
        else req.send();
    }

    var statusCode = 0;
    try {
        statusCode = req.Status || req.status || 0;
    } catch (scErr) {
        return fail("decode_failed", "failed to read HTTP status code: " + ((scErr && scErr.message) ? String(scErr.message) : String(scErr)));
    }
    if (typeof statusCode !== "number" || statusCode < 100 || statusCode > 599) {
        return fail("decode_failed", "invalid HTTP status code: " + String(statusCode));
    }
    var statusText = "";
    try { statusText = String(req.StatusText || req.statusText || ""); } catch (stErr) {}
    var respHeaders = "";
    try {
        if (typeof req.GetAllResponseHeaders !== "undefined") respHeaders = String(req.GetAllResponseHeaders() || "");
        else if (typeof req.getAllResponseHeaders !== "undefined") respHeaders = String(req.getAllResponseHeaders() || "");
    } catch (rhErr) {
        return fail("decode_failed", "failed to read response headers: " + ((rhErr && rhErr.message) ? String(rhErr.message) : String(rhErr)));
    }

    var respBytes = [];
    var truncated = false;
    if (method !== "HEAD" && statusCode !== 204 && statusCode !== 304) {
        var gotBin = false;
        try {
            var rbVal = (typeof req.ResponseBody !== "undefined") ? req.ResponseBody : req.responseBody;
            if (rbVal && typeof rbVal.length === "number") {
                var takeLen = rbVal.length > maxBody ? maxBody : rbVal.length;
                if (rbVal.length > maxBody) truncated = true;
                respBytes = new Array(takeLen);
                for (var bi = 0; bi < takeLen; bi++) respBytes[bi] = rbVal[bi] & 255;
                gotBin = true;
            } else if (rbVal && typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
                var stm = Server.CreateObject("ADODB.Stream");
                if (stm && typeof stm.Open !== "undefined") {
                    try {
                        stm.Type = 1;
                        stm.Open();
                        stm.Write(rbVal);
                        var totalSize = (typeof stm.Size === "number" && stm.Size >= 0) ? stm.Size : -1;
                        if (totalSize > maxBody) truncated = true;
                        var limitBytes = (totalSize >= 0 && totalSize < maxBody) ? totalSize : maxBody;
                        stm.Position = 0;
                        stm.Type = 2;
                        stm.Charset = "iso-8859-1";
                        respBytes = new Array(limitBytes);
                        var written = 0;
                        var chunkCap = 8192;
                        var cp1252 = {8364:128,8218:130,402:131,8222:132,8230:133,8224:134,8225:135,710:136,8240:137,352:138,8249:139,338:140,381:142,8216:145,8217:146,8220:147,8221:148,8226:149,8211:150,8212:151,732:152,8482:153,353:154,8250:155,339:156,382:158,376:159};
                        while (written < limitBytes && !stm.EOS) {
                            var want = limitBytes - written;
                            if (want > chunkCap) want = chunkCap;
                            var part = stm.ReadText(want);
                            if (!part || part.length === 0) break;
                            for (var li = 0; li < part.length && written < limitBytes; li++) {
                                var ch = part.charCodeAt(li);
                                respBytes[written++] = ch > 255 ? (cp1252[ch] || (ch & 255)) : ch;
                            }
                        }
                        if (!truncated && !stm.EOS) {
                            var probe = stm.ReadText(1);
                            if (probe && probe.length > 0) truncated = true;
                        }
                        if (written < respBytes.length) respBytes.length = written;
                        gotBin = true;
                    } finally {
                        try { stm.Close(); } catch (closeErr) {}
                    }
                }
            }
        } catch (rbErr) {}
        if (!gotBin) {
            var rText = "";
            try { rText = String(req.ResponseText || req.responseText || ""); } catch (rtErr) {}
            var bounded = strToUtf8BytesBounded(rText, maxBody);
            respBytes = bounded.bytes;
            truncated = bounded.truncated;
        }
    }

    var finalUrl = rawUrl;
    if (backend === "winhttp") {
        try {
            var eff = req.Option(1);
            if (eff && String(eff).length > 0) finalUrl = String(eff);
        } catch (fuErr) {}
    }

    ctx.put("ok", "1");
    ctx.put("sc", String(statusCode));
    ctx.put("st", statusText);
    ctx.put("pv", "HTTP/1.1");
    ctx.put("rh", respHeaders);
    ctx.putBytes("rb", respBytes);
    ctx.put("z", "");
    ctx.put("sz", String(respBytes.length));
    ctx.put("tr", truncated ? "1" : "0");
    ctx.put("ms", String(new Date().getTime() - t0));
    ctx.put("b", backend);
    ctx.put("fu", finalUrl);
    return true;
} catch (ex) {
    var num = (ex && typeof ex.number === "number") ? (ex.number & 0xffff) : 0;
    var code = (num === 12002) ? "timeout" : ((num === 12038 || num === 12044 || num === 12045 || num === 12175) ? "tls_failed" : "request_failed");
    var msg = (ex && ex.message) ? String(ex.message) : String(ex);
    return fail(code, msg);
}
