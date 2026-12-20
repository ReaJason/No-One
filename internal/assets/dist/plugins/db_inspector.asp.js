// NoOne Site Database Inspector Plugin (db.inspector v1.0.0) for Classic ASP (Strict ES3 JScript).
// Read-only, best-effort discovery of Application/Session connection strings, environment variables,
// webroot config files (global.asa, web.config, conn.asp, config.asp, *.udl), and local DB files.

if (action === "close") { return true; }
if (action !== "exec") { return false; }

function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }
function isBin(v) { return v && typeof v === "object" && typeof v.length === "number" && v._bin === true; }
function isList(v) { return v && typeof v === "object" && typeof v.length === "number" && v._bin !== true; }

function bytesToUtf8Str(arr) {
    var out = [], i = 0, n = arr.length, b0, b1, b2, b3, cp;
    while (i < n) {
        b0 = arr[i++] & 255;
        if (b0 < 0x80) { out.push(String.fromCharCode(b0)); }
        else if ((b0 & 0xe0) === 0xc0 && i < n) { b1 = arr[i++] & 0x3f; out.push(String.fromCharCode(((b0 & 0x1f) << 6) | b1)); }
        else if ((b0 & 0xf0) === 0xe0 && i + 1 < n) { b1 = arr[i++] & 0x3f; b2 = arr[i++] & 0x3f; out.push(String.fromCharCode(((b0 & 0x0f) << 12) | (b1 << 6) | b2)); }
        else if ((b0 & 0xf8) === 0xf0 && i + 2 < n) {
            b1 = arr[i++] & 0x3f; b2 = arr[i++] & 0x3f; b3 = arr[i++] & 0x3f;
            cp = (((b0 & 0x07) << 18) | (b1 << 12) | (b2 << 6) | b3) - 0x10000;
            out.push(String.fromCharCode(0xd800 | (cp >> 10), 0xdc00 | (cp & 0x3ff)));
        } else { out.push(String.fromCharCode(b0)); }
    }
    return out.join("");
}

function strToUtf8Bytes(str) {
    var out = [], i, c, c2, cp;
    for (i = 0; i < str.length; i++) {
        c = str.charCodeAt(i);
        if (c < 0x80) { out.push(c); }
        else if (c < 0x800) { out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f)); }
        else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
            c2 = str.charCodeAt(++i);
            cp = 0x10000 + (((c & 0x3ff) << 10) | (c2 & 0x3ff));
            out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
        } else { out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f)); }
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
        } else { out.push(str.charAt(i)); }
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
    if (v instanceof Array) {
        parts = [];
        for (i = 0; i < v.length; i++) { parts.push(jsonEncode(v[i])); }
        return "[" + parts.join(",") + "]";
    }
    if (typeof v === "object") {
        parts = [];
        for (k in v) {
            if (v.hasOwnProperty(k)) {
                parts.push(jsonEscStr(k) + ":" + jsonEncode(v[k]));
            }
        }
        return "{" + parts.join(",") + "}";
    }
    return "null";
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

function argStr(k, d) {
    var v = ctx.get(k);
    return (v !== null && typeof v !== "undefined") ? valToStr(v, d) : d;
}

function argInt(k, d) {
    var s = trimStr(argStr(k, ""));
    if (s.length === 0) { return d; }
    var n = parseInt(s, 10);
    return isFinite(n) ? n : d;
}

function argRoots() {
    var out = [], v = ctx.get("roots"), i, s, lines;
    if (v === null || typeof v === "undefined") { return out; }
    if (isList(v)) {
        for (i = 0; i < v.length; i++) {
            s = trimStr(valToStr(v[i], ""));
            if (s.length > 0) { out.push(s); }
        }
    } else {
        lines = valToStr(v, "").split(/\r?\n/);
        for (i = 0; i < lines.length; i++) {
            s = trimStr(lines[i]);
            if (s.length > 0) { out.push(s); }
        }
    }
    return out;
}

function fail(code, msg) {
    ctx.put("ok", false);
    ctx.put("error_code", code || "inspect_failed");
    ctx.put("error_message", msg || code || "inspect_failed");
    return true;
}

function succeed(obj) {
    var jsonStr = jsonEncode(obj);
    var rjBytes = strToUtf8Bytes(jsonStr);
    ctx.put("ok", true);
    ctx.putBytes("rj", rjBytes);
    ctx.put("z", "");
    ctx.put("sz", String(rjBytes.length));
    return true;
}

function normWinPath(p) {
    return trimStr(p).replace(/\//g, "\\").replace(/\\+$/, "").toLowerCase();
}

function isPathUnderRoots(candPath, roots) {
    if (!roots || roots.length === 0) { return true; }
    if (!candPath || candPath.length === 0) { return false; }
    var normC = normWinPath(candPath), i, normR;
    for (i = 0; i < roots.length; i++) {
        normR = normWinPath(roots[i]);
        if (normC === normR) { return true; }
        if (normC.indexOf(normR + "\\") === 0) { return true; }
    }
    return false;
}

function newCandidate(st, sd, conf) {
    return {
        source_type: st,
        source_detail: sd || "",
        confidence: conf || "medium",
        engine: "",
        name_hint: "",
        host: "",
        port: 0,
        database: "",
        schema: "",
        path: "",
        username: "",
        password: "",
        url: "",
        connection_string: "",
        driver_class: "",
        driver_libs: [],
        pool_type: "",
        properties: {}
    };
}

function looksLikeConnStr(s) {
    var trimmed = trimStr(s);
    if (trimmed.length === 0 || trimmed.length > 1024) { return false; }
    var ch0 = trimmed.charAt(0);
    if (ch0 === "{" || ch0 === "[" || trimmed.indexOf("\n") >= 0 || trimmed.indexOf("\r") >= 0) { return false; }
    var low = trimmed.toLowerCase();
    if (low.indexOf("=") < 0 || low.indexOf(";") < 0) { return false; }
    return (low.indexOf("provider=") >= 0 || low.indexOf("driver=") >= 0 || low.indexOf("server=") >= 0 || low.indexOf("data source=") >= 0 || low.indexOf("dsn=") >= 0)
        && (low.indexOf("database=") >= 0 || low.indexOf("initial catalog=") >= 0 || low.indexOf("data source=") >= 0 || low.indexOf("uid=") >= 0 || low.indexOf("user id=") >= 0 || low.indexOf("pwd=") >= 0 || low.indexOf("password=") >= 0 || low.indexOf("dbq=") >= 0);
}

function looksLikeDbUrl(s) {
    var low = trimStr(s).toLowerCase();
    return low.indexOf("mysql://") === 0 || low.indexOf("mariadb://") === 0
        || low.indexOf("postgres://") === 0 || low.indexOf("postgresql://") === 0
        || low.indexOf("sqlserver://") === 0 || low.indexOf("mssql://") === 0
        || low.indexOf("oracle://") === 0 || low.indexOf("sqlite://") === 0
        || low.indexOf("jdbc:") === 0;
}

function inferEngineFromConnStr(cs) {
    var low = ("" + cs).toLowerCase();
    if (low.indexOf("sqloledb") >= 0 || low.indexOf("sqlncli") >= 0 || low.indexOf("msoledbsql") >= 0 || low.indexOf("sql server") >= 0 || low.indexOf("initial catalog") >= 0) { return "sqlserver"; }
    if (low.indexOf("mysql") >= 0) { return "mysql"; }
    if (low.indexOf("mariadb") >= 0) { return "mariadb"; }
    if (low.indexOf("postgres") >= 0 || low.indexOf("psqlodbc") >= 0) { return "postgresql"; }
    if (low.indexOf("oracle") >= 0 || low.indexOf("oraoledb") >= 0) { return "oracle"; }
    if (low.indexOf("sqlite") >= 0) { return "sqlite"; }
    return "generic";
}

function parseConnStrFields(cs, c) {
    var parts = ("" + cs).split(";"), i, eq, k, v, comma;
    for (i = 0; i < parts.length; i++) {
        eq = parts[i].indexOf("=");
        if (eq <= 0) { continue; }
        k = trimStr(parts[i].substring(0, eq)).toLowerCase();
        v = trimStr(parts[i].substring(eq + 1));
        if (v.length === 0) { continue; }
        if (k === "server" || k === "data source" || k === "host") {
            if (/\.(mdb|accdb|sqlite|sqlite3|db)$/i.test(v)) {
                if (c.path.length === 0) { c.path = v; }
            } else if (c.host.length === 0) {
                comma = v.indexOf(",");
                if (comma > 0) {
                    c.host = trimStr(v.substring(0, comma));
                    if (c.port <= 0) { c.port = parseInt(trimStr(v.substring(comma + 1)), 10) || 0; }
                } else {
                    c.host = v;
                }
            }
        } else if (k === "dbq") {
            if (c.path.length === 0) { c.path = v; }
        } else if (k === "port") {
            if (c.port <= 0) { c.port = parseInt(v, 10) || 0; }
        } else if (k === "database" || k === "initial catalog") {
            if (c.database.length === 0) { c.database = v; }
        } else if (k === "uid" || k === "user id" || k === "user" || k === "username") {
            if (c.username.length === 0) { c.username = v; }
        } else if (k === "pwd" || k === "password") {
            if (c.password.length === 0) { c.password = v; }
        }
    }
    if (c.engine.length === 0) { c.engine = inferEngineFromConnStr(cs); }
}

function createCom(progId) {
    try {
        if (typeof Server !== "undefined" && Server.CreateObject) { return Server.CreateObject(progId); }
    } catch (e1) {}
    try {
        if (typeof ActiveXObject !== "undefined") { return new ActiveXObject(progId); }
    } catch (e2) {}
    return null;
}

var t0 = new Date().getTime();
try {
    var subAction = trimStr(argStr("a", "inspect")).toLowerCase();
    if (subAction.length === 0) { subAction = "inspect"; }
    if (subAction !== "inspect") {
        return fail("invalid_argument", "unsupported action: " + subAction);
    }

    var roots = argRoots();
    var maxFiles = clamp(argInt("max_files", 64), 1, 256);
    var MAX_CANDIDATES = 128;
    var MAX_SCAN_DEPTH = 4;
    var MAX_CONFIG_BYTES = 262144;

    var candidates = [];
    var availableDrivers = [];
    var warnings = [];

    // 1. Probe ADODB availability
    try {
        var adoTest = createCom("ADODB.Connection");
        if (adoTest) {
            availableDrivers.push({
                driver_class: "ADODB.Connection",
                jar_path: "",
                engine_hint: "generic",
                provider: "ADODB",
                backend: "adodb"
            });
        }
    } catch (eAdo) {
        warnings.push("adodb probe: " + eAdo.message);
    }

    // 2. Application.Contents & Session.Contents
    var inspectAspContents = function (coll, scopeName) {
        try {
            if (typeof coll === "undefined" || coll === null || typeof Enumerator === "undefined") { return; }
            var en = new Enumerator(coll);
            for (; !en.atEnd(); en.moveNext()) {
                var key = "" + en.item();
                var val = null;
                try {
                    if (typeof coll === "function") { val = coll(key); }
                    else if (coll.Item) { val = coll.Item(key); }
                    else { val = coll[key]; }
                } catch (eGet) {}
                if (typeof val === "string") {
                    if (looksLikeConnStr(val) || looksLikeDbUrl(val)) {
                        var c = newCandidate("memory_pool", scopeName + ".Contents:" + key, "high");
                        c.name_hint = key;
                        if (looksLikeDbUrl(val)) { c.url = val; } else { c.connection_string = val; }
                        candidates.push(c);
                    }
                }
            }
        } catch (eC) {
            warnings.push(scopeName + " inspection: " + eC.message);
        }
    };
    if (typeof Application !== "undefined" && Application && Application.Contents) {
        inspectAspContents(Application.Contents, "Application");
    }
    if (typeof Session !== "undefined" && Session && Session.Contents) {
        inspectAspContents(Session.Contents, "Session");
    }

    // 3. WScript.Shell Process Environment Variables
    var envVer = "JScript";
    var envOs = "Windows";
    try {
        var sh = createCom("WScript.Shell");
        if (sh) {
            var env = sh.Environment("PROCESS");
            try {
                var osVal = "";
                if (typeof env === "function") { osVal = "" + env("OS"); }
                else if (env && env.Item) { osVal = "" + env.Item("OS"); }
                if (osVal.length > 0 && osVal !== "undefined") { envOs = osVal; }
            } catch (eOs) {}
            if (typeof Enumerator !== "undefined") {
                var een = new Enumerator(env);
                for (; !een.atEnd(); een.moveNext()) {
                    var item = "" + een.item();
                    var eq = item.indexOf("=");
                    if (eq <= 0) { continue; }
                    var ek = trimStr(item.substring(0, eq));
                    var ev = trimStr(item.substring(eq + 1));
                    if (ek.length === 0 || ev.length === 0) { continue; }
                    if (looksLikeConnStr(ev) || looksLikeDbUrl(ev)) {
                        var ec = newCandidate("env_var", "env:" + ek, "high");
                        ec.name_hint = ek;
                        if (looksLikeDbUrl(ev)) { ec.url = ev; } else { ec.connection_string = ev; }
                        candidates.push(ec);
                    }
                }
            }
        }
    } catch (eEnv) {
        warnings.push("env inspection: " + eEnv.message);
    }

    // 4. Scripting.FileSystemObject bounded scan
    try {
        var fso = createCom("Scripting.FileSystemObject");
        if (fso && typeof fso.FolderExists === "function") {
            var scanRoots = [];
            var ri;
            if (roots.length > 0) {
                for (ri = 0; ri < roots.length; ri++) {
                    if (fso.FolderExists(roots[ri]) || (typeof fso.FileExists === "function" && fso.FileExists(roots[ri]))) {
                        scanRoots.push(roots[ri]);
                    }
                }
            } else {
                try {
                    if (typeof Server !== "undefined" && Server.MapPath) {
                        var webRoot = "" + Server.MapPath("/");
                        if (webRoot.length > 0 && fso.FolderExists(webRoot)) { scanRoots.push(webRoot); }
                    }
                } catch (eMp) {}
            }

            var scanned = 0;
            var visitedDirs = {};

            var readTextSafe = function (filePath) {
                var ts = null;
                try {
                    ts = fso.OpenTextFile(filePath, 1, false);
                    var txt = ts.ReadAll();
                    ts.Close();
                    return txt;
                } catch (eRt) {
                    try { if (ts) { ts.Close(); } } catch (eCl) {}
                    return "";
                }
            };

            var extractStringsFromAspText = function (txt, fp, st) {
                var re = /"([^"\r\n]{12,512})"/g, m, s, c;
                while ((m = re.exec(txt)) !== null) {
                    if (candidates.length >= MAX_CANDIDATES) { break; }
                    s = trimStr(m[1]);
                    if (looksLikeConnStr(s) || looksLikeDbUrl(s)) {
                        c = newCandidate(st, fp, "high");
                        c.name_hint = fso.GetFileName(fp);
                        if (looksLikeDbUrl(s)) { c.url = s; } else { c.connection_string = s; }
                        candidates.push(c);
                    }
                }
            };

            var inspectAspFile = function (fileObj) {
                if (scanned >= maxFiles || candidates.length >= MAX_CANDIDATES) { return; }
                var fp = "" + fileObj.Path;
                var name = ("" + fileObj.Name).toLowerCase();

                if (/\.(mdb|accdb|sqlite|sqlite3)$/i.test(name)) {
                    var lc = newCandidate("local_db_file", fp, "high");
                    lc.name_hint = "" + fileObj.Name;
                    lc.path = fp;
                    lc.engine = /\.sqlite3?$/i.test(name) ? "sqlite" : "generic";
                    if (lc.engine === "generic") {
                        lc.connection_string = "Provider=Microsoft.Jet.OLEDB.4.0;Data Source=" + fp + ";";
                    }
                    candidates.push(lc);
                    return;
                }

                var isCfg = (name === "global.asa" || name === "web.config" || name === "conn.asp"
                    || name === "config.asp" || name === "db.asp" || name === ".env"
                    || name.indexOf(".env.") === 0 || /\.udl$/i.test(name));
                if (!isCfg) { return; }
                if (fileObj.Size <= 0 || fileObj.Size > MAX_CONFIG_BYTES) { return; }

                scanned++;
                var txt = readTextSafe(fp);
                if (txt.length === 0) { return; }

                if (/\.udl$/i.test(name)) {
                    var udlLines = txt.split(/\r?\n/), ui, ul;
                    for (ui = 0; ui < udlLines.length; ui++) {
                        ul = trimStr(udlLines[ui]);
                        if (looksLikeConnStr(ul)) {
                            var uc = newCandidate("config_file", fp, "high");
                            uc.name_hint = "" + fileObj.Name;
                            uc.connection_string = ul;
                            candidates.push(uc);
                        }
                    }
                } else {
                    extractStringsFromAspText(txt, fp, (name === "global.asa" || name === "web.config") ? "framework_config" : "config_file");
                }
            };

            var walkFolder = function (folderPath, depth) {
                if (scanned >= maxFiles || candidates.length >= MAX_CANDIDATES || depth > MAX_SCAN_DEPTH) { return; }
                var key = normWinPath(folderPath);
                if (visitedDirs[key]) { return; }
                visitedDirs[key] = true;

                try {
                    var folder = fso.GetFolder(folderPath);
                    var fEnum = new Enumerator(folder.Files);
                    for (; !fEnum.atEnd(); fEnum.moveNext()) {
                        if (scanned >= maxFiles || candidates.length >= MAX_CANDIDATES) { break; }
                        inspectAspFile(fEnum.item());
                    }
                    if (depth < MAX_SCAN_DEPTH) {
                        var dEnum = new Enumerator(folder.SubFolders);
                        for (; !dEnum.atEnd(); dEnum.moveNext()) {
                            if (scanned >= maxFiles || candidates.length >= MAX_CANDIDATES) { break; }
                            var sub = dEnum.item();
                            var sn = ("" + sub.Name).toLowerCase();
                            if (sn === ".git" || sn === "node_modules" || sn === "logs") { continue; }
                            walkFolder("" + sub.Path, depth + 1);
                        }
                    }
                } catch (eWalk) {}
            };

            for (ri = 0; ri < scanRoots.length; ri++) {
                if (typeof fso.FileExists === "function" && fso.FileExists(scanRoots[ri])) {
                    inspectAspFile(fso.GetFile(scanRoots[ri]));
                } else if (fso.FolderExists(scanRoots[ri])) {
                    walkFolder(scanRoots[ri], 0);
                }
            }
        }
    } catch (eFs) {
        warnings.push("filesystem inspection: " + eFs.message);
    }

    // 5. Enrich, filter by roots, deduplicate
    var finalCandidates = [], seenMap = {}, ci, cand, dkey;
    for (ci = 0; ci < candidates.length && finalCandidates.length < MAX_CANDIDATES; ci++) {
        cand = candidates[ci];
        if (cand.connection_string.length > 0) {
            parseConnStrFields(cand.connection_string, cand);
        }
        if (cand.engine.length === 0) { cand.engine = "generic"; }

        if (roots.length > 0) {
            if (cand.path.length > 0 && !isPathUnderRoots(cand.path, roots)) { continue; }
            if (cand.source_type === "local_db_file" || cand.source_type === "config_file" || cand.source_type === "framework_config") {
                if (!isPathUnderRoots(cand.source_detail, roots)) { continue; }
            }
        }

        dkey = cand.engine + "|" + cand.url + "|" + cand.connection_string + "|" + cand.path + "|" + cand.source_type;
        if (seenMap[dkey]) { continue; }
        seenMap[dkey] = true;
        finalCandidates.push(cand);
    }

    return succeed({
        kind: "site_db_inspection",
        runtime: {
            language: "asp",
            version: envVer,
            os: envOs
        },
        candidates: finalCandidates,
        available_drivers: availableDrivers,
        warnings: warnings,
        elapsed_ms: new Date().getTime() - t0
    });
} catch (ex) {
    return fail("inspect_failed", ex && ex.message ? ex.message : String(ex));
}
