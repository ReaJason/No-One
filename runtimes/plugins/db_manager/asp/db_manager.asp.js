if (action === "close") { return true; }
if (action !== "exec") { return false; }

function trimStr(s) {
    return s ? ("" + s).replace(/^\s+|\s+$/g, "") : "";
}

function clamp(v, lo, hi) {
    return v < lo ? lo : (v > hi ? hi : v);
}

function isBin(v) {
    return v && typeof v === "object" && typeof v.length === "number" && v._bin === true;
}

function isList(v) {
    return v && typeof v === "object" && typeof v.length === "number" && v._bin !== true;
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
            b1 = arr[i++] & 0x3f;
            b2 = arr[i++] & 0x3f;
            out.push(String.fromCharCode(((b0 & 0x0f) << 12) | (b1 << 6) | b2));
        } else if ((b0 & 0xf8) === 0xf0 && i + 2 < n) {
            b1 = arr[i++] & 0x3f;
            b2 = arr[i++] & 0x3f;
            b3 = arr[i++] & 0x3f;
            cp = (((b0 & 0x07) << 18) | (b1 << 12) | (b2 << 6) | b3) - 0x10000;
            out.push(String.fromCharCode(0xd800 | (cp >> 10), 0xdc00 | (cp & 0x3ff)));
        } else {
            out.push(String.fromCharCode(b0));
        }
    }
    return out.join("");
}

function strToUtf8Bytes(str) {
    var out = [], i, c, c2, cp;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c < 0x80) {
            out.push(c);
        } else if (c < 0x800) {
            out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
        } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
            c2 = str.charCodeAt(++i);
            cp = 0x10000 + (((c & 0x3ff) << 10) | (c2 & 0x3ff));
            out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
        } else {
            out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
        }
    }
    return out;
}

function utf8ByteLen(str) {
    var total = 0, i, c;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c < 0x80) {
            total += 1;
        } else if (c < 0x800) {
            total += 2;
        } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
            i++;
            total += 4;
        } else {
            total += 3;
        }
    }
    return total;
}

function truncateUtf8Str(str, maxBytes) {
    var bytes = 0, i, c, step;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c < 0x80) {
            step = 1;
        } else if (c < 0x800) {
            step = 2;
        } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
            step = 4;
        } else {
            step = 3;
        }
        if (bytes + step > maxBytes) {
            return { text: str.substring(0, i), truncated: true };
        }
        bytes += step;
        if (step === 4) { i++; }
    }
    return { text: str, truncated: false };
}

function bytesToBase64(b) {
    var alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    var out = [], i, n = b.length, b0, b1, b2;
    for (i = 0; i < n; i += 3) {
        b0 = b[i] & 255;
        b1 = (i + 1 < n) ? (b[i + 1] & 255) : 0;
        b2 = (i + 2 < n) ? (b[i + 2] & 255) : 0;
        out.push(alpha.charAt(b0 >>> 2));
        out.push(alpha.charAt(((b0 & 3) << 4) | (b1 >>> 4)));
        out.push((i + 1 < n) ? alpha.charAt(((b1 & 15) << 2) | (b2 >>> 6)) : "=");
        out.push((i + 2 < n) ? alpha.charAt(b2 & 63) : "=");
    }
    return out.join("");
}

function base64ToBytes(s) {
    var clean = trimStr(s);
    if (clean.length === 0) { return []; }
    var alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    var out = [], i, c0, c1, c2, c3, n = clean.length;
    for (i = 0; i < n; i += 4) {
        c0 = alpha.indexOf(clean.charAt(i));
        c1 = alpha.indexOf(clean.charAt(i + 1));
        c2 = clean.charAt(i + 2) === "=" ? -1 : alpha.indexOf(clean.charAt(i + 2));
        c3 = clean.charAt(i + 3) === "=" ? -1 : alpha.indexOf(clean.charAt(i + 3));
        if (c0 < 0 || c1 < 0) { break; }
        out.push(((c0 << 2) | (c1 >>> 4)) & 255);
        if (c2 >= 0) { out.push((((c1 & 15) << 4) | (c2 >>> 2)) & 255); }
        if (c3 >= 0) { out.push((((c2 & 3) << 6) | c3) & 255); }
    }
    return out;
}

function hexToBytes(h) {
    var out = [], i;
    for (i = 0; i + 1 < h.length; i += 2) {
        out.push(parseInt(h.substr(i, 2), 16) & 255);
    }
    return out;
}

function jsonEscStr(s) {
    var str = "" + s, out = ["\""], i, c, hex;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c === 34) { out.push("\\\""); }
        else if (c === 92) { out.push("\\\\"); }
        else if (c === 8) { out.push("\\b"); }
        else if (c === 12) { out.push("\\f"); }
        else if (c === 10) { out.push("\\n"); }
        else if (c === 13) { out.push("\\r"); }
        else if (c === 9) { out.push("\\t"); }
        else if (c < 32) {
            hex = c.toString(16);
            while (hex.length < 4) { hex = "0" + hex; }
            out.push("\\u" + hex);
        } else {
            out.push(str.charAt(i));
        }
    }
    out.push("\"");
    return out.join("");
}

function jsonEncode(v) {
    var i, parts, k, first;
    if (v === null || typeof v === "undefined") { return "null"; }
    if (typeof v === "boolean") { return v ? "true" : "false"; }
    if (typeof v === "number") { return isFinite(v) ? String(v) : "null"; }
    if (typeof v === "string") { return jsonEscStr(v); }
    if (typeof v === "object") {
        if (isList(v)) {
            parts = ["["];
            for (i = 0; i < v.length; i++) {
                if (i > 0) { parts.push(","); }
                parts.push(jsonEncode(v[i]));
            }
            parts.push("]");
            return parts.join("");
        }
        parts = ["{"];
        first = true;
        for (k in v) {
            if (Object.prototype.hasOwnProperty.call(v, k) && typeof v[k] !== "undefined") {
                if (!first) { parts.push(","); }
                first = false;
                parts.push(jsonEscStr(k) + ":" + jsonEncode(v[k]));
            }
        }
        parts.push("}");
        return parts.join("");
    }
    return "null";
}

function mapGet(m, key) {
    if (!m || typeof m !== "object") { return null; }
    if (typeof m["k_" + key] !== "undefined") { return m["k_" + key]; }
    if (typeof m[key] !== "undefined") { return m[key]; }
    return null;
}

function valToStr(v, def) {
    if (v === null || typeof v === "undefined") { return def; }
    if (typeof v === "object") {
        if (v._ntlvType === "int64") { return String(v.value); }
        if (isBin(v)) { return bytesToUtf8Str(v); }
        return def;
    }
    return String(v);
}

function valToInt(v, def) {
    if (v === null || typeof v === "undefined" || v === "") { return def; }
    if (typeof v === "number") { return isFinite(v) ? Math.floor(v) : def; }
    if (typeof v === "object" && v._ntlvType === "int64") { return v.value; }
    var n = parseInt(trimStr(valToStr(v, "")), 10);
    return isFinite(n) ? n : def;
}

function valToOptInt(v) {
    if (v === null || typeof v === "undefined" || v === "") { return null; }
    var n = valToInt(v, NaN);
    return isFinite(n) ? n : null;
}

function valToBool(v, def) {
    if (v === null || typeof v === "undefined" || v === "") { return def; }
    if (typeof v === "boolean") { return v; }
    if (typeof v === "number") { return v !== 0; }
    var s = trimStr(valToStr(v, "")).toLowerCase();
    if (s === "1" || s === "true" || s === "yes" || s === "on") { return true; }
    if (s === "0" || s === "false" || s === "no" || s === "off") { return false; }
    return def;
}

function argStr(k, d) {
    var v = ctx.get(k);
    return (v !== null && typeof v !== "undefined") ? valToStr(v, d) : d;
}

function argInt(k, d) {
    return valToInt(ctx.get(k), d);
}

function argOptInt(k) {
    return valToOptInt(ctx.get(k));
}

function argBool(k, d) {
    return valToBool(ctx.get(k), d);
}

function mapStr(m, k, d) {
    var v = mapGet(m, k);
    return (v !== null && typeof v !== "undefined") ? valToStr(v, d) : d;
}

function mapInt(m, k, d) {
    return valToInt(mapGet(m, k), d);
}

function mapBool(m, k, d) {
    return valToBool(mapGet(m, k), d);
}

function fail(code, msg, sqlState, vendorCode, failedIndex) {
    ctx.put("ok", "0");
    ctx.put("mode", "stateless");
    ctx.put("sid", "");
    ctx.put("error_code", code || "exec_failed");
    ctx.put("error_message", msg || code || "exec_failed");
    if (sqlState && sqlState.length > 0) { ctx.put("sql_state", String(sqlState)); }
    if (vendorCode && vendorCode.length > 0) { ctx.put("vendor_code", String(vendorCode)); }
    if (typeof failedIndex === "number" && isFinite(failedIndex) && failedIndex >= 0) {
        ctx.put("failed_index", String(Math.floor(failedIndex)));
    }
    return true;
}

function succeed(obj) {
    var jsonStr = jsonEncode(obj);
    var rjBytes = strToUtf8Bytes(jsonStr);
    ctx.put("ok", "1");
    ctx.put("mode", "stateless");
    ctx.put("sid", "");
    ctx.putBytes("rj", rjBytes);
    ctx.put("z", "");
    ctx.put("sz", String(rjBytes.length));
    return true;
}

function getProcessArch() {
    try {
        if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
            var sh = Server.CreateObject("WScript.Shell");
            var arch = "" + sh.Environment("PROCESS")("PROCESSOR_ARCHITECTURE");
            if (arch && arch.length > 0) { return arch; }
        }
    } catch (e) {}
    return "unknown";
}

function getRuntimeInfo() {
    var ver = "JScript";
    try {
        if (typeof ScriptEngine === "function") {
            ver = ScriptEngine() + " " + ScriptEngineMajorVersion() + "." + ScriptEngineMinorVersion();
        }
    } catch (e) {}
    return {
        language: "asp",
        version: ver,
        os: "Windows_NT",
        arch: getProcessArch()
    };
}

function classifyAdoError(msg, sqlState, nativeErr, comNum, fallback) {
    var code = fallback || "exec_failed";
    var ss = trimStr(sqlState || "").toUpperCase();
    var m = String(msg || "");
    var lowNum = (typeof comNum === "number") ? (comNum & 0xffff) : 0;

    if (lowNum === 3706 || ss === "IM002" || ss === "IM003" ||
        /provider cannot be found|data source name not found|specified driver could not be loaded/i.test(m)) {
        return "provider_missing";
    }
    if (ss.length >= 2) {
        var cls = ss.substring(0, 2);
        if (ss === "42501") { code = "permission_denied"; }
        else if (ss === "42P01" || ss === "42703" || ss === "42S02" || ss === "42S22") { code = "object_not_found"; }
        else if (ss === "57014") { code = "cancelled"; }
        else if (ss === "HYT00" || ss === "HYT01") { code = "timeout"; }
        else if (ss === "25006") { code = "read_only_violation"; }
        else if (cls === "08") { code = "connect_failed"; }
        else if (cls === "28") { code = "auth_failed"; }
        else if (cls === "23") { code = "constraint_violation"; }
        else if (cls === "40") { code = "transaction_conflict"; }
        else if (cls === "42") { code = "sql_syntax_error"; }
    }
    if (code === (fallback || "exec_failed")) {
        if (/timeout|timed out/i.test(m)) { code = "timeout"; }
        else if (/login failed|access denied|authentication failed|ORA-01017/i.test(m)) { code = "auth_failed"; }
        else if (/UNIQUE constraint|FOREIGN KEY|NOT NULL|CHECK constraint|PRIMARY KEY|duplicate key|violation/i.test(m)) { code = "constraint_violation"; }
        else if (/no such table|no such column|invalid object name|doesn't exist|ORA-00942/i.test(m)) { code = "object_not_found"; }
        else if (/syntax error|incorrect syntax/i.test(m)) { code = "sql_syntax_error"; }
        else if (/read-only|readonly/i.test(m)) { code = "read_only_violation"; }
        else if (/TLS|SSL|certificate/i.test(m)) { code = "tls_failed"; }
        else if (/deadlock|locked/i.test(m)) { code = "transaction_conflict"; }
        else if (/unable to open|cannot connect|server does not exist/i.test(m)) { code = "connect_failed"; }
    }
    return code;
}

function extractAdoError(conn, ex, fallback) {
    var msg = (ex && (ex.message || ex.description)) ? String(ex.message || ex.description) : String(ex || "ADODB error");
    var comNum = (ex && typeof ex.number === "number") ? ex.number : 0;
    var ss = "";
    var nativeErr = "";
    try {
        if (conn && conn.Errors && conn.Errors.Count > 0) {
            var e0 = conn.Errors.Item(0);
            if (e0) {
                if (e0.Description) { msg = String(e0.Description); }
                if (e0.SQLState) { ss = String(e0.SQLState); }
                if (typeof e0.NativeError === "number" && e0.NativeError !== 0) { nativeErr = String(e0.NativeError); }
                if (typeof e0.Number === "number" && e0.Number !== 0) { comNum = e0.Number; }
            }
        }
    } catch (ignored) {}
    var code = classifyAdoError(msg, ss, nativeErr, comNum, fallback);
    return { code: code, message: msg, sqlState: ss, vendorCode: nativeErr };
}

function comBinToBytes(val, maxBytes) {
    if (val === null || typeof val === "undefined") { return { bytes: [], size: 0, truncated: false }; }
    if (typeof val === "object" && typeof val.length === "number") {
        var total = val.length;
        var take = total > maxBytes ? maxBytes : total;
        var arr = new Array(take), i;
        for (i = 0; i < take; i++) { arr[i] = val[i] & 255; }
        return { bytes: arr, size: total, truncated: total > maxBytes };
    }
    if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
        var stm = null;
        try {
            stm = Server.CreateObject("ADODB.Stream");
            stm.Type = 1;
            stm.Open();
            stm.Write(val);
            var sz = (typeof stm.Size === "number" && stm.Size >= 0) ? stm.Size : 0;
            var limit = sz > maxBytes ? maxBytes : sz;
            stm.Position = 0;
            stm.Type = 2;
            stm.Charset = "iso-8859-1";
            var out = new Array(limit);
            var pos = 0, part, j;
            var cp1252 = {8364:128,8218:130,402:131,8222:132,8230:133,8224:134,8225:135,710:136,8240:137,352:138,8249:139,338:140,381:142,8216:145,8217:146,8220:147,8221:148,8226:149,8211:150,8212:151,732:152,8482:153,353:154,8250:155,339:156,382:158,376:159};
            while (pos < limit && !stm.EOS) {
                var want = limit - pos;
                if (want > 8192) { want = 8192; }
                part = stm.ReadText(want);
                if (!part || part.length === 0) { break; }
                for (j = 0; j < part.length && pos < limit; j++) {
                    var ch = part.charCodeAt(j);
                    out[pos++] = ch > 255 ? (cp1252[ch] || (ch & 255)) : ch;
                }
            }
            if (pos < out.length) { out.length = pos; }
            return { bytes: out, size: sz, truncated: sz > maxBytes };
        } catch (e) {
            throw {
                _errCode: "exec_failed",
                message: "binary stream conversion failed: " + String((e && (e.message || e.description)) ? (e.message || e.description) : e)
            };
        } finally {
            try { if (stm) { stm.Close(); } } catch (ce) {}
        }
    }
    throw { _errCode: "exec_failed", message: "ADODB.Stream unavailable for binary conversion" };
}

function bytesToComBin(arr) {
    if (typeof Server === "undefined" || !Server || typeof Server.CreateObject === "undefined") { return arr; }
    var stm = Server.CreateObject("ADODB.Stream");
    try {
        stm.Type = 2;
        stm.Charset = "iso-8859-1";
        stm.Open();
        var s = [], i;
        for (i = 0; i < arr.length; i++) { s.push(String.fromCharCode(arr[i] & 255)); }
        stm.WriteText(s.join(""));
        stm.Position = 0;
        stm.Type = 1;
        return stm.Read();
    } finally {
        try { stm.Close(); } catch (ce) {}
    }
}

function pad2(n) { return n < 10 ? "0" + n : String(n); }
function pad4(n) { var s = String(n); while (s.length < 4) { s = "0" + s; } return s; }

function formatDateValue(d) {
    var dt = new Date(d);
    if (isNaN(dt.getTime())) { return String(d); }
    return pad4(dt.getFullYear()) + "-" + pad2(dt.getMonth() + 1) + "-" + pad2(dt.getDate()) + " " +
        pad2(dt.getHours()) + ":" + pad2(dt.getMinutes()) + ":" + pad2(dt.getSeconds());
}

function mapAdoType(t) {
    if (t === 2 || t === 3 || t === 16 || t === 17 || t === 18 || t === 19 || t === 20 || t === 21) {
        return { kind: "int", nativeType: "INTEGER", isBin: false };
    }
    if (t === 4 || t === 5) {
        return { kind: "float", nativeType: "DOUBLE", isBin: false };
    }
    if (t === 6 || t === 14 || t === 131 || t === 139) {
        return { kind: "decimal", nativeType: "NUMERIC", isBin: false };
    }
    if (t === 11) {
        return { kind: "bool", nativeType: "BOOLEAN", isBin: false };
    }
    if (t === 7 || t === 133) {
        return { kind: "date", nativeType: "DATE", isBin: false };
    }
    if (t === 134 || t === 145) {
        return { kind: "time", nativeType: "TIME", isBin: false };
    }
    if (t === 135 || t === 146) {
        return { kind: "timestamp", nativeType: "TIMESTAMP", isBin: false };
    }
    if (t === 72) {
        return { kind: "uuid", nativeType: "GUID", isBin: false };
    }
    if (t === 128 || t === 204 || t === 205) {
        return { kind: "binary", nativeType: "VARBINARY", isBin: true };
    }
    if (t === 8 || t === 129 || t === 130 || t === 200 || t === 201 || t === 202 || t === 203) {
        return { kind: "text", nativeType: "VARCHAR", isBin: false };
    }
    return { kind: "unknown", nativeType: "ADO_" + String(t), isBin: false };
}

function buildConnString(c) {
    var cs = trimStr(mapStr(c, "connstr", ""));
    if (cs.length > 0) { return cs; }
    var dsn = trimStr(mapStr(c, "dsn", ""));
    if (dsn.length > 0) { return dsn; }
    var engine = trimStr(mapStr(c, "engine", "")).toLowerCase();
    var driver = trimStr(mapStr(c, "driver", ""));
    var host = trimStr(mapStr(c, "host", "127.0.0.1"));
    var port = mapInt(c, "port", 0);
    var db = trimStr(mapStr(c, "database", ""));
    var user = mapStr(c, "user", "");
    var pass = mapStr(c, "pass", "");
    if (engine === "sqlite") {
        var drv = driver.length > 0 ? driver : "SQLite3 ODBC Driver";
        return "Driver={" + drv + "};Database=" + db + ";";
    }
    if (engine === "sqlserver") {
        var prov = driver.length > 0 ? driver : "MSOLEDBSQL";
        var srv = port > 0 ? (host + "," + port) : host;
        return "Provider=" + prov + ";Server=" + srv + ";Database=" + db + ";Uid=" + user + ";Pwd=" + pass + ";";
    }
    if (engine === "mysql" || engine === "mariadb" || engine === "gaussdb_mysql") {
        var mdrv = driver.length > 0 ? driver : "MySQL ODBC 8.0 Unicode Driver";
        return "Driver={" + mdrv + "};Server=" + host + ";Port=" + (port > 0 ? port : 3306) + ";Database=" + db + ";User=" + user + ";Password=" + pass + ";Option=3;";
    }
    if (engine === "postgresql" || engine === "opengauss" || engine === "gaussdb" || engine === "kingbase") {
        var pdrv = driver.length > 0 ? driver : "PostgreSQL Unicode";
        return "Driver={" + pdrv + "};Server=" + host + ";Port=" + (port > 0 ? port : 5432) + ";Database=" + db + ";Uid=" + user + ";Pwd=" + pass + ";";
    }
    if (engine === "oracle") {
        var oprov = driver.length > 0 ? driver : "OraOLEDB.Oracle";
        return "Provider=" + oprov + ";Data Source=//" + host + ":" + (port > 0 ? port : 1521) + "/" + db + ";User ID=" + user + ";Password=" + pass + ";";
    }
    return "";
}

function decodeParamBytes(val) {
    if (isBin(val)) { return val; }
    if (val && typeof val === "object") {
        var b64 = mapGet(val, "$bin");
        if (b64 !== null) { return base64ToBytes(valToStr(b64, "")); }
    }
    var s = valToStr(val, "");
    if (s.length >= 2 && (s.substr(0, 2) === "\\x" || s.substr(0, 2) === "\\X")) {
        return hexToBytes(s.substr(2));
    }
    return base64ToBytes(s);
}

var t0 = new Date().getTime();
var subAction = trimStr(argStr("a", "")).toLowerCase();
if (subAction.length === 0) {
    return fail("invalid_argument", "action (a) is required");
}

var baseCaps = {
    transactions_interactive: false,
    transactions_batch: true,
    cursors: false,
    cancel: false,
    ddl_extract: true,
    binary_cells: true,
    read_only_session: true,
    structured_mutate: true,
    meta_fallback: false
};

if (subAction === "close") {
    return succeed({
        kind: "ok",
        elapsed_ms: new Date().getTime() - t0
    });
}

if (subAction === "hello") {
    var adoOk = false;
    try {
        if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
            var testConn = Server.CreateObject("ADODB.Connection");
            if (testConn) { adoOk = true; }
        }
    } catch (e) {}
    return succeed({
        kind: "hello",
        plugin_id: "db.manager",
        plugin_ver: "1.0.0",
        runtime: getRuntimeInfo(),
        backends: [
            { backend: "adodb", available: adoOk, engines: ["sqlserver", "mysql", "mariadb", "postgresql", "oracle", "sqlite", "dm", "gaussdb", "kingbase", "generic"] }
        ],
        capabilities: baseCaps,
        elapsed_ms: new Date().getTime() - t0
    });
}

if (subAction === "drivers") {
    var adoAvail = false;
    var adoVer = "";
    try {
        if (typeof Server !== "undefined" && Server && typeof Server.CreateObject !== "undefined") {
            var probeConn = Server.CreateObject("ADODB.Connection");
            if (probeConn) {
                adoAvail = true;
                try { adoVer = String(probeConn.Version || ""); } catch (ve) {}
            }
        }
    } catch (e) {}
    var driverNames = [
        "MSOLEDBSQL",
        "SQLOLEDB",
        "SQLite3 ODBC Driver",
        "MySQL ODBC 8.0 Unicode Driver",
        "PostgreSQL Unicode",
        "OraOLEDB.Oracle"
    ];
    var candidates = [];
    var di;
    for (di = 0; di < driverNames.length; di++) {
        candidates.push({
            driver: driverNames[di],
            loaded: adoAvail,
            source: "adodb",
            compatible: adoAvail
        });
    }
    return succeed({
        kind: "drivers",
        runtime: getRuntimeInfo(),
        backends: [
            { backend: "adodb", available: adoAvail, version: adoVer, engines: ["sqlserver", "mysql", "mariadb", "postgresql", "oracle", "sqlite", "dm", "gaussdb", "kingbase", "generic"] }
        ],
        candidates: candidates,
        elapsed_ms: new Date().getTime() - t0
    });
}

if (subAction === "tx" || subAction === "fetch" || subAction === "close_cursor" || subAction === "cancel" || subAction === "meta_fallback") {
    return fail("capability_unsupported", "action " + subAction + " is not supported on stateless Classic ASP runtime");
}

if (subAction !== "open" && subAction !== "test" && subAction !== "ping" && subAction !== "query" && subAction !== "exec") {
    return fail("invalid_argument", "unsupported action: " + subAction);
}

if (typeof Server === "undefined" || !Server || typeof Server.CreateObject === "undefined") {
    return fail("provider_missing", "ASP Server.CreateObject is unavailable");
}

var c = ctx.get("c") || {};
var connStr = buildConnString(c);
if (connStr.length === 0) {
    return fail("invalid_argument", "connection string (connstr/dsn) or engine host/database is required");
}

var user = mapStr(c, "user", "");
var pass = mapStr(c, "pass", "");
var engine = trimStr(mapStr(c, "engine", "")).toLowerCase();
var connectTimeoutMs = clamp(mapInt(c, "connect_timeout_ms", 10000), 200, 30000);
var queryTimeoutMs = clamp(argInt("to", mapInt(c, "query_timeout_ms", 15000)), 200, 30000);
var readOnly = argBool("ro", mapBool(c, "read_only", false));
var previewBytes = clamp(argInt("pb", mapInt(c, "preview_bytes", 16384)), 64, 65536);
var maxRows = clamp(argInt("mx", 200), 0, 1000);
var byteBudget = clamp(argInt("bb", 524288), 256, 524288);
var afterList = mapGet(c, "after");
var q = trimStr(argStr("q", ""));
var pList = ctx.get("p");
var stList = ctx.get("st");
var stBoundsRaw = ctx.get("st_bounds");
var stBounds = [];
var hasStBounds = false;
if (isList(stBoundsRaw)) {
    var sbi, sbItem, sbMin, sbMax;
    for (sbi = 0; sbi < stBoundsRaw.length; sbi++) {
        sbItem = stBoundsRaw[sbi];
        if (sbItem && typeof sbItem === "object") {
            sbMin = valToOptInt(mapGet(sbItem, "min_aff"));
            sbMax = valToOptInt(mapGet(sbItem, "max_aff"));
            if (sbMin !== null || sbMax !== null) {
                stBounds.push({ minAff: sbMin, maxAff: sbMax });
                hasStBounds = true;
                continue;
            }
        }
        stBounds.push(null);
    }
}
var atomic = argBool("atomic", false);
var minAff = argOptInt("min_aff");
var maxAff = argOptInt("max_aff");

var conn = null;
var inTrans = false;
var currentBatchIdx = -1;

try {
    conn = Server.CreateObject("ADODB.Connection");
    if (!conn) {
        return fail("provider_missing", "ADODB.Connection COM object unavailable");
    }
    conn.ConnectionTimeout = Math.max(1, Math.ceil(connectTimeoutMs / 1000));
    conn.CommandTimeout = Math.max(1, Math.ceil(queryTimeoutMs / 1000));
    try { conn.CursorLocation = 2; } catch (clErr) {}
    var roApplied = false;
    var openWarnings = [];
    if (readOnly) {
        try {
            conn.Mode = 1;
            roApplied = true;
        } catch (modeErr) {
            roApplied = false;
            openWarnings.push("ADODB conn.Mode = 1 failed: " + String((modeErr && (modeErr.message || modeErr.description)) ? (modeErr.message || modeErr.description) : modeErr));
        }
    }

    if (user.length > 0 && connStr.toLowerCase().indexOf("uid=") < 0 && connStr.toLowerCase().indexOf("user") < 0) {
        conn.Open(connStr, user, pass);
    } else {
        conn.Open(connStr);
    }

    if (readOnly) {
        if (engine === "postgresql" || engine === "opengauss" || engine === "gaussdb" || engine === "kingbase") {
            try {
                conn.Execute("SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY");
                roApplied = true;
            } catch (roPgErr) {
                roApplied = false;
                openWarnings.push("SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY failed: " + String((roPgErr && (roPgErr.message || roPgErr.description)) ? (roPgErr.message || roPgErr.description) : roPgErr));
            }
        } else if (engine === "mysql" || engine === "mariadb" || engine === "gaussdb_mysql") {
            try {
                conn.Execute("SET SESSION TRANSACTION READ ONLY");
                roApplied = true;
            } catch (roMyErr) {
                roApplied = false;
                openWarnings.push("SET SESSION TRANSACTION READ ONLY failed: " + String((roMyErr && (roMyErr.message || roMyErr.description)) ? (roMyErr.message || roMyErr.description) : roMyErr));
            }
        } else if (roApplied) {
            try {
                if (conn.Mode !== 1) {
                    roApplied = false;
                    openWarnings.push("ADODB provider did not honor read-only Mode=1");
                }
            } catch (chkModeErr) {}
        }
        if (!roApplied) {
            baseCaps.read_only_session = false;
        }
    }

    var dbmsName = engine || "ADODB";
    var dbmsVer = "";
    var provName = "";
    try { provName = String(conn.Provider || ""); } catch (pErr) {}
    try { dbmsName = String(conn.Properties("DBMS Name").Value || dbmsName); } catch (dnErr) {}
    try { dbmsVer = String(conn.Properties("DBMS Version").Value || ""); } catch (dvErr) {}
    var serverInfo = {
        product: dbmsName,
        version: dbmsVer,
        driver: provName || "ADODB",
        driver_version: (function () { try { return String(conn.Version || ""); } catch (e) { return ""; } })(),
        backend: "adodb"
    };
    var sessionInfo = {
        mode: "stateless",
        transaction: "none",
        read_only: roApplied
    };

    if (isList(afterList)) {
        var ai;
        for (ai = 0; ai < afterList.length; ai++) {
            var asql = trimStr(valToStr(afterList[ai], ""));
            if (asql.length > 0) {
                try { conn.Execute(asql); } catch (afterErr) {}
            }
        }
    }

    if (subAction === "open" || subAction === "test" || subAction === "ping") {
        try { conn.Close(); } catch (ce0) {}
        var openPayload = {
            kind: "ok",
            server: serverInfo,
            session: sessionInfo,
            capabilities: baseCaps,
            elapsed_ms: new Date().getTime() - t0
        };
        if (openWarnings.length > 0) {
            openPayload.warnings = openWarnings;
        }
        return succeed(openPayload);
    }

    function executeOne(sqlText, params) {
        var cmd = Server.CreateObject("ADODB.Command");
        cmd.ActiveConnection = conn;
        cmd.CommandType = 1;
        cmd.CommandTimeout = Math.max(1, Math.ceil(queryTimeoutMs / 1000));
        cmd.CommandText = sqlText;

        if (isList(params) && params.length > 0) {
            var pi, item, pk, pv, paramObj, strVal, binArr;
            for (pi = 0; pi < params.length; pi++) {
                item = params[pi];
                pk = trimStr(mapStr(item, "k", "text")).toLowerCase();
                pv = mapGet(item, "v");
                if (pk === "null" || pv === null || typeof pv === "undefined") {
                    paramObj = cmd.CreateParameter("p" + pi, 202, 1, 1, null);
                } else if (pk === "int") {
                    var iv = valToInt(pv, 0);
                    if (iv >= -2147483648 && iv <= 2147483647) {
                        paramObj = cmd.CreateParameter("p" + pi, 3, 1, 4, iv);
                    } else {
                        strVal = valToStr(pv, "0");
                        paramObj = cmd.CreateParameter("p" + pi, 202, 1, Math.max(1, strVal.length), strVal);
                    }
                } else if (pk === "float") {
                    paramObj = cmd.CreateParameter("p" + pi, 5, 1, 8, Number(valToStr(pv, "0")));
                } else if (pk === "bool") {
                    paramObj = cmd.CreateParameter("p" + pi, 11, 1, 1, valToBool(pv, false));
                } else if (pk === "binary") {
                    binArr = decodeParamBytes(pv);
                    paramObj = cmd.CreateParameter("p" + pi, binArr.length > 8000 ? 205 : 204, 1, Math.max(1, binArr.length), bytesToComBin(binArr));
                } else {
                    strVal = valToStr(pv, "");
                    paramObj = cmd.CreateParameter("p" + pi, strVal.length > 4000 ? 203 : 202, 1, Math.max(1, strVal.length), strVal);
                }
                cmd.Parameters.Append(paramObj);
            }
        }

        var affBox = -1;
        var rs = null;
        try {
            rs = cmd.Execute();

            var isOpen = false;
            try { isOpen = (rs && rs.State === 1); } catch (stErr) { isOpen = false; }

            if (!isOpen) {
                var rcSql = "SELECT @@ROWCOUNT";
                if (engine === "sqlite") { rcSql = "SELECT changes()"; }
                else if (engine === "mysql" || engine === "mariadb" || engine === "gaussdb_mysql") { rcSql = "SELECT ROW_COUNT()"; }
                var affRs = null;
                try {
                    affRs = conn.Execute(rcSql);
                    if (affRs && affRs.State === 1 && !affRs.EOF) {
                        var av = affRs.Fields.Item(0).Value;
                        if (typeof av === "number" && isFinite(av)) { affBox = Math.floor(av); }
                    }
                } catch (affErr) {
                    affBox = -1;
                } finally {
                    try { if (affRs) { affRs.Close(); } } catch (ceAff) {}
                }
                return { kind: "update", affected_rows: affBox };
            }

            var colCount = rs.Fields.Count;
            var columns = [];
            var colInfo = [];
            var fi, fld, fType, mapped, attrs;
            for (fi = 0; fi < colCount; fi++) {
                fld = rs.Fields.Item(fi);
                fType = fld.Type;
                mapped = mapAdoType(fType);
                attrs = 0;
                try { attrs = fld.Attributes || 0; } catch (ae) {}
                colInfo.push({ isBin: mapped.isBin, adoType: fType });
                columns.push({
                    name: String(fld.Name || ("col_" + fi)),
                    label: String(fld.Name || ("col_" + fi)),
                    kind: mapped.kind,
                    native_type: mapped.nativeType,
                    precision: (function (f) { try { return Number(f.Precision) || 0; } catch (e) { return 0; } })(fld),
                    scale: (function (f) { try { return Number(f.NumericScale) || 0; } catch (e) { return 0; } })(fld),
                    nullable: (attrs & 0x20) !== 0,
                    schema: "",
                    table: ""
                });
            }

            var baseShell = {
                kind: "rows",
                server: serverInfo,
                session: sessionInfo,
                columns: columns,
                rows: [],
                row_count: 0,
                has_more: false,
                truncated: false,
                budget_exhausted: false,
                elapsed_ms: 0,
                capabilities: baseCaps
            };
            var usedBytes = utf8ByteLen(jsonEncode(baseShell)) + 64;
            var rows = [];
            var hasMore = false;
            var truncated = false;
            var budgetExhausted = false;

            while (!rs.EOF) {
                if (maxRows === 0 || rows.length >= maxRows) {
                    hasMore = true;
                    break;
                }
                var outRow = [];
                for (fi = 0; fi < colCount; fi++) {
                    fld = rs.Fields.Item(fi);
                    var rawVal = null;
                    var isNullVal = false;
                    var actSize = -1;
                    try { actSize = fld.ActualSize; } catch (asErr) {}
                    if (colInfo[fi].isBin) {
                        if (actSize === -1) {
                            try {
                                rawVal = fld.Value;
                            } catch (ve1) {
                                throw {
                                    _errCode: "exec_failed",
                                    message: "failed to read binary column " + columns[fi].name + ": " + String((ve1 && (ve1.message || ve1.description)) ? (ve1.message || ve1.description) : ve1)
                                };
                            }
                            if (rawVal === null || typeof rawVal === "undefined") { isNullVal = true; }
                        } else if (actSize === 0) {
                            rawVal = [];
                        } else {
                            try {
                                var wantBin = actSize > previewBytes ? previewBytes : actSize;
                                rawVal = fld.GetChunk(wantBin);
                            } catch (gcErr) {
                                try {
                                    rawVal = fld.Value;
                                } catch (ve2) {
                                    throw {
                                        _errCode: "exec_failed",
                                        message: "failed to read binary column " + columns[fi].name + ": " + String((ve2 && (ve2.message || ve2.description)) ? (ve2.message || ve2.description) : ve2)
                                    };
                                }
                            }
                            if (rawVal === null || typeof rawVal === "undefined") { isNullVal = true; }
                        }
                        if (isNullVal) {
                            outRow.push(null);
                        } else {
                            var binObj = comBinToBytes(rawVal, previewBytes);
                            var fullSz = (actSize >= binObj.size) ? actSize : binObj.size;
                            var isBinTrunc = binObj.truncated || (fullSz > previewBytes);
                            if (isBinTrunc) { truncated = true; }
                            outRow.push({
                                "$bin": bytesToBase64(binObj.bytes),
                                size: fullSz,
                                truncated: isBinTrunc
                            });
                        }
                    } else {
                        if ((colInfo[fi].adoType === 201 || colInfo[fi].adoType === 203) && actSize > previewBytes) {
                            try {
                                rawVal = fld.GetChunk(previewBytes);
                                truncated = true;
                            } catch (gc2) {
                                rawVal = fld.Value;
                            }
                        } else {
                            rawVal = fld.Value;
                        }
                        if (rawVal === null || typeof rawVal === "undefined") {
                            outRow.push(null);
                        } else if (typeof rawVal === "unknown") {
                            var unkBin = comBinToBytes(rawVal, previewBytes);
                            if (unkBin.truncated) { truncated = true; }
                            outRow.push({
                                "$bin": bytesToBase64(unkBin.bytes),
                                size: unkBin.size,
                                truncated: unkBin.truncated
                            });
                        } else if (typeof rawVal === "boolean") {
                            outRow.push(rawVal ? "true" : "false");
                        } else if (typeof rawVal === "date" || (rawVal instanceof Date)) {
                            outRow.push(formatDateValue(rawVal));
                        } else {
                            var decStr = truncateUtf8Str(String(rawVal), previewBytes);
                            if (decStr.truncated) { truncated = true; }
                            outRow.push(decStr.text);
                        }
                    }
                }
                var rowBytes = utf8ByteLen(jsonEncode(outRow)) + (rows.length > 0 ? 1 : 0);
                if (usedBytes + rowBytes > byteBudget) {
                    if (rows.length === 0) {
                        throw {
                            _errCode: "result_too_large",
                            message: "single row exceeds response byte budget (" + byteBudget + " bytes)"
                        };
                    }
                    hasMore = true;
                    truncated = true;
                    budgetExhausted = true;
                    break;
                }
                rows.push(outRow);
                usedBytes += rowBytes;
                rs.MoveNext();
            }

            return {
                kind: "rows",
                columns: columns,
                rows: rows,
                row_count: rows.length,
                has_more: hasMore,
                truncated: truncated,
                budget_exhausted: budgetExhausted
            };
        } finally {
            try { if (rs) { rs.Close(); } } catch (rc2) {}
        }
    }

    if (subAction === "exec" && isList(stList) && stList.length > 0) {
        var needBatchTx = atomic || hasStBounds;
        if (needBatchTx) {
            conn.BeginTrans();
            inTrans = true;
        }
        var results = [];
        var totalAff = 0;
        var usedBatchBytes = 256;
        var batchReserve = 384;
        var batchTruncated = false;
        var batchBudgetExhausted = false;
        var si, bnd, stAff, itemBytes;
        for (si = 0; si < stList.length; si++) {
            var stmtSql = trimStr(valToStr(stList[si], ""));
            if (stmtSql.length === 0) { continue; }
            currentBatchIdx = si;
            var sr = executeOne(stmtSql, null);
            bnd = (si < stBounds.length) ? stBounds[si] : null;
            if (bnd !== null) {
                if (sr.kind === "update" && (typeof sr.affected_rows !== "number" || sr.affected_rows < 0)) {
                    if (inTrans) {
                        try { conn.RollbackTrans(); } catch (rbB1) {}
                        inTrans = false;
                    }
                    try { conn.Close(); } catch (ceB1) {}
                    return fail("capability_unsupported", "statement #" + si + ": affected row count unavailable from ADODB provider", "", "", si);
                }
                stAff = (sr.kind === "rows") ? sr.row_count : sr.affected_rows;
                if ((bnd.minAff !== null && stAff < bnd.minAff) || (bnd.maxAff !== null && stAff > bnd.maxAff)) {
                    if (inTrans) {
                        try { conn.RollbackTrans(); } catch (rbB2) {}
                        inTrans = false;
                    }
                    try { conn.Close(); } catch (ceB2) {}
                    return fail("constraint_violation", "statement #" + si + ": affected rows " + stAff + " outside expected bounds", "", "", si);
                }
            }
            sr.index = si;
            if (typeof sr.affected_rows === "number" && sr.affected_rows > 0) {
                totalAff += sr.affected_rows;
            }
            if (sr.truncated) { batchTruncated = true; }
            if (sr.budget_exhausted) { batchBudgetExhausted = true; }
            if (!batchBudgetExhausted) {
                itemBytes = utf8ByteLen(jsonEncode(sr)) + (results.length > 0 ? 1 : 0);
                if (usedBatchBytes + itemBytes + batchReserve > byteBudget) {
                    batchTruncated = true;
                    batchBudgetExhausted = true;
                } else {
                    results.push(sr);
                    usedBatchBytes += itemBytes;
                }
            }
        }
        currentBatchIdx = -1;
        if (inTrans) {
            conn.CommitTrans();
            inTrans = false;
        }
        try { conn.Close(); } catch (ce1) {}
        var batchOut = {
            kind: "batch",
            server: serverInfo,
            session: sessionInfo,
            affected_rows: totalAff,
            results: results,
            elapsed_ms: new Date().getTime() - t0,
            capabilities: baseCaps
        };
        if (batchTruncated) { batchOut.truncated = true; }
        if (batchBudgetExhausted) { batchOut.budget_exhausted = true; }
        return succeed(batchOut);
    }

    if (q.length === 0) {
        try { conn.Close(); } catch (ce2) {}
        return fail("invalid_argument", "q or st is required");
    }

    var checkBounds = (subAction === "exec") && (minAff !== null || maxAff !== null);
    if (checkBounds) {
        conn.BeginTrans();
        inTrans = true;
    }

    var res = executeOne(q, pList);
    if (checkBounds) {
        if (res.kind === "update" && (typeof res.affected_rows !== "number" || res.affected_rows < 0)) {
            if (inTrans) {
                try { conn.RollbackTrans(); } catch (rbErr0) {}
                inTrans = false;
            }
            try { conn.Close(); } catch (ce30) {}
            return fail("capability_unsupported", "affected row count unavailable from ADODB provider; cannot enforce min_aff/max_aff guard");
        }
        var aff = (res.kind === "rows") ? res.row_count : res.affected_rows;
        if ((minAff !== null && aff < minAff) || (maxAff !== null && aff > maxAff)) {
            if (inTrans) {
                try { conn.RollbackTrans(); } catch (rbErr) {}
                inTrans = false;
            }
            try { conn.Close(); } catch (ce3) {}
            return fail("constraint_violation", "affected rows " + aff + " outside expected bounds");
        }
        if (inTrans) {
            conn.CommitTrans();
            inTrans = false;
        }
    }

    try { conn.Close(); } catch (ce4) {}
    res.server = serverInfo;
    res.session = sessionInfo;
    res.capabilities = baseCaps;
    res.elapsed_ms = new Date().getTime() - t0;
    return succeed(res);
} catch (ex) {
    if (inTrans && conn) {
        try { conn.RollbackTrans(); } catch (rb2) {}
    }
    var failIdx = currentBatchIdx >= 0 ? currentBatchIdx : null;
    if (ex && ex._errCode) {
        try { if (conn) { conn.Close(); } } catch (ce5a) {}
        return fail(ex._errCode, ex.message || ex._errCode, "", "", failIdx);
    }
    var mapped = extractAdoError(conn, ex, "exec_failed");
    try { if (conn) { conn.Close(); } } catch (ce5) {}
    return fail(mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode, failIdx);
}
