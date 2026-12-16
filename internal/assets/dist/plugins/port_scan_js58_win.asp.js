if (action === "close") return true;
if (action !== "exec") return false;

function argStr(k, def) { var v = ctx.getStr(k); return (v !== null && v.length > 0) ? v : def; }
function argInt(k, def) { var n = parseInt(argStr(k, ""), 10); return isFinite(n) ? n : def; }
function clamp(v, lo, hi) { return v < lo ? lo : (v > hi ? hi : v); }
function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function fail(code, msg) {
  ctx.put("ok", "0");
  ctx.put("error_code", code);
  ctx.put("error_message", msg || code);
  return true;
}

var t0 = new Date().getTime();
var ip = trimStr(argStr("ip", ""));
if (!ip.length) return fail("invalid_ip", "ip is required");

var ports = [], i, p, rawP = ctx.get("p");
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
if (!ports.length) return fail("invalid_ports", "ports list is required");
if (ports.length > 1024) return fail("invalid_ports", "too many ports");

var timeoutMs = clamp(argInt("t", 800), 100, 5000);
var conc = clamp(argInt("c", 32), 1, 32);
if (conc > ports.length) conc = ports.length;
var hardDeadline = t0 + clamp(argInt("d", 15000), 500, 25000);

var progId = "", backend = "", isWinHttp = false, probeObj = null;
if (typeof Server !== "undefined" && Server.CreateObject) {
  try {
    probeObj = Server.CreateObject("WinHttp.WinHttpRequest.5.1");
    if (probeObj) { progId = "WinHttp.WinHttpRequest.5.1"; backend = "winhttp"; isWinHttp = true; }
  } catch (e1) {}
  if (!progId) {
    try {
      probeObj = Server.CreateObject("MSXML2.ServerXMLHTTP.6.0");
      if (probeObj) { progId = "MSXML2.ServerXMLHTTP.6.0"; backend = "xmlhttp"; }
    } catch (e2) {}
  }
}
if (!progId) return fail("com_unavailable", "WinHTTP/ServerXMLHTTP COM object unavailable");

var host = (ip.indexOf(":") >= 0 && ip.charAt(0) !== "[") ? ("[" + ip + "]") : ip;
var ioTimeout = timeoutMs < 300 ? timeoutMs : 300;
var xmlHasWait = !isWinHttp && (typeof probeObj.waitForResponse === "function");
probeObj = null;

var openSend = isWinHttp
  ? function(url) { var r = Server.CreateObject(progId); r.SetTimeouts(timeoutMs, timeoutMs, ioTimeout, ioTimeout); r.Open("HEAD", url, true); r.Send(); return r; }
  : function(url) { var r = Server.CreateObject(progId); r.setTimeouts(timeoutMs, timeoutMs, ioTimeout, ioTimeout); r.open("HEAD", url, true); r.send(); return r; };
var pollReady = isWinHttp
  ? function(r) { return !!r.WaitForResponse(0); }
  : (xmlHasWait ? function(r) { return !!r.waitForResponse(0); } : function(r) { return r.readyState === 4; });
var readStatus = isWinHttp ? function(r) { return r.Status || 0; } : function(r) { return r.status || 0; };
var abortReq = isWinHttp ? function(r) { try { r.Abort(); } catch (ig) {} } : function(r) { try { r.abort(); } catch (ig) {} };

function isOpenErr(err, req) {
  var code = (err && typeof err.number === "number") ? (err.number & 0xffff) : 0;
  if (code === 12152 || code === 12030 || code === 12150 || code === 12154 || code === 12156) return true;
  if (code === 12002 && !isWinHttp) {
    try { if (req && req.readyState >= 2) return true; } catch (ig) {}
  }
  return false;
}

var open = [], checked = 0, idx = 0;
while (idx < ports.length && new Date().getTime() < hardDeadline) {
  var batch = [];
  while (idx < ports.length && batch.length < conc && new Date().getTime() < hardDeadline) {
    var port = ports[idx++];
    try {
      batch.push({ req: openSend("http://" + host + ":" + port + "/"), port: port, done: false, exp: new Date().getTime() + timeoutMs });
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
        if (pollReady(item.req)) {
          var st = 0;
          try { st = readStatus(item.req); } catch (se2) { if (isOpenErr(se2, item.req)) st = 1; }
          if (st > 0) open.push(item.port);
          item.done = true; pending--; checked++;
        } else if (now >= item.exp) {
          if (!isWinHttp) { try { if (item.req.readyState >= 2) open.push(item.port); } catch (ig2) {} }
          abortReq(item.req);
          item.done = true; pending--; checked++;
        }
      } catch (we) {
        if (isOpenErr(we, item.req)) open.push(item.port);
        item.done = true; pending--; checked++;
      }
    }
  }
  for (i = 0; i < batch.length; i++) {
    if (!batch[i].done) abortReq(batch[i].req);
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
