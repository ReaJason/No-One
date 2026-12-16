// NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for Classic ASP (Strict ES3 JScript).
// Uses async WinHttpRequest / ServerXMLHTTP batches for concurrent in-process TCP port probing.

if (action === "close") { return true; }
if (action !== "exec") { return false; }

function argStr(k, d) { var v = ctx.getStr(k); return (v !== null && v.length > 0) ? v : d; }
function argInt(k, d) { var s = argStr(k, ""), n = parseInt(s, 10); return isFinite(n) ? n : d; }
function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }
function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function fail(code, msg) { ctx.put("ok", "0"); ctx.put("error_code", code); ctx.put("error_message", msg || code); return true; }

var t0 = new Date().getTime();
var ip = trimStr(argStr("ip", ""));
if (ip.length === 0) return fail("invalid_ip", "ip is required");

var ports = [], i, p;
var rawP = ctx.get("p");
if (rawP && rawP._bin === true && rawP.length >= 2 && (rawP.length % 2) === 0) {
    for (i = 0; i < rawP.length; i += 2) {
        p = ((rawP[i] & 255) << 8) | (rawP[i + 1] & 255);
        if (p >= 1 && p <= 65535) ports.push(p);
    }
} else {
    var csv = trimStr(argStr("ports", ""));
    if (csv.length > 0) {
        var toks = csv.split(/[\s,]+/);
        for (i = 0; i < toks.length; i++) {
            p = parseInt(toks[i], 10);
            if (isFinite(p) && p >= 1 && p <= 65535) ports.push(p);
        }
    }
}
if (ports.length === 0) return fail("invalid_ports", "ports list is required");
if (ports.length > 1024) return fail("invalid_ports", "too many ports");

var timeoutMs = clamp(argInt("t", 800), 100, 5000);
var conc = clamp(argInt("c", 16), 1, 16);
if (conc > ports.length) conc = ports.length;
var deadlineMs = clamp(argInt("d", 15000), 500, 25000);
var hardDeadline = t0 + deadlineMs;

var progId = "", backend = "";
var progs = [["WinHttp.WinHttpRequest.5.1", "winhttp"], ["MSXML2.ServerXMLHTTP.6.0", "xmlhttp"], ["MSXML2.ServerXMLHTTP", "xmlhttp"]];
for (i = 0; i < progs.length; i++) {
    try {
        if (typeof Server !== "undefined" && Server.CreateObject) {
            var testObj = Server.CreateObject(progs[i][0]);
            if (testObj) { progId = progs[i][0]; backend = progs[i][1]; break; }
        }
    } catch (e) {}
}
if (progId.length === 0) return fail("com_unavailable", "WinHTTP/ServerXMLHTTP COM object unavailable");

function isOpenErr(e, req) {
    var code = (e && typeof e.number === "number") ? (e.number & 0xffff) : 0;
    if (code === 12152 || code === 12030 || code === 12150 || code === 12154 || code === 12156) return true;
    if (code === 12002) {
        try { if (req && typeof req.readyState === "number" && req.readyState >= 2) return true; } catch (ig) {}
    }
    return false;
}

var host = (ip.indexOf(":") >= 0 && ip.charAt(0) !== "[") ? ("[" + ip + "]") : ip;
var ioTimeout = timeoutMs < 300 ? timeoutMs : 300;
var open = [], checked = 0, idx = 0;

while (idx < ports.length && new Date().getTime() < hardDeadline) {
    var batch = [];
    while (idx < ports.length && batch.length < conc && new Date().getTime() < hardDeadline) {
        var port = ports[idx++];
        var url = "http://" + host + ":" + port + "/";
        try {
            var req = Server.CreateObject(progId);
            if (typeof req.SetTimeouts === "function") req.SetTimeouts(timeoutMs, timeoutMs, ioTimeout, ioTimeout);
            else if (typeof req.setTimeouts === "function") req.setTimeouts(timeoutMs, timeoutMs, ioTimeout, ioTimeout);
            if (typeof req.Open === "function") { req.Open("HEAD", url, true); req.Send(); }
            else { req.open("HEAD", url, true); req.send(); }
            batch.push({ req: req, port: port, done: false, exp: new Date().getTime() + timeoutMs });
        } catch (se) {
            checked++;
            if (isOpenErr(se, null)) open.push(port);
        }
    }

    var pending = batch.length;
    while (pending > 0 && new Date().getTime() < hardDeadline) {
        var now = new Date().getTime();
        for (i = 0; i < batch.length; i++) {
            var item = batch[i];
            if (item.done) continue;
            try {
                var ready = false;
                if (typeof item.req.WaitForResponse === "function") ready = !!item.req.WaitForResponse(0);
                else if (typeof item.req.waitForResponse === "function") ready = !!item.req.waitForResponse(0);
                else ready = (item.req.readyState === 4);
                if (ready) {
                    var st = 0;
                    try { st = item.req.Status || item.req.status || 0; } catch (se2) { if (isOpenErr(se2, item.req)) st = 1; }
                    if (st > 0) open.push(item.port);
                    item.done = true; pending--; checked++;
                } else if (now >= item.exp) {
                    try { if (typeof item.req.readyState === "number" && item.req.readyState >= 2) open.push(item.port); } catch (ig2) {}
                    try { if (typeof item.req.Abort === "function") item.req.Abort(); else if (typeof item.req.abort === "function") item.req.abort(); } catch (ig3) {}
                    item.done = true; pending--; checked++;
                }
            } catch (we) {
                if (isOpenErr(we, item.req)) open.push(item.port);
                item.done = true; pending--; checked++;
            }
        }
    }
    for (i = 0; i < batch.length; i++) {
        if (!batch[i].done) {
            try { if (typeof batch[i].req.Abort === "function") batch[i].req.Abort(); else if (typeof batch[i].req.abort === "function") batch[i].req.abort(); } catch (ig4) {}
        }
    }
}

var packed = [];
for (i = 0; i < open.length; i++) {
    packed.push((open[i] >>> 8) & 255);
    packed.push(open[i] & 255);
}
ctx.put("ok", "1");
ctx.putBytes("o", packed);
ctx.put("n", String(checked));
ctx.put("ms", String(new Date().getTime() - t0));
ctx.put("b", backend);
return true;
