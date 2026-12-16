if (action === "close") return true;
if (action !== "exec") return false;

function argStr(k, def) { var v = ctx.getStr(k); return (v !== null && v.length > 0) ? v : def; }
function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function cleanTab(s) { return s ? ("" + s).replace(/[\t\r\n]+/g, " ") : ""; }
function fail(code, msg) { ctx.put("ok", "0"); ctx.put("error_code", code); ctx.put("error_message", msg || code); return true; }
function killExec(ex) { if (ex) { try { ex.Terminate(); } catch (ig) {} } }

var t0 = new Date().getTime();
var mode = trimStr(argStr("m", "all")).toLowerCase();
if (mode !== "proc" && mode !== "net") mode = "all";
var tArg = parseInt(argStr("t", "8000"), 10);
var timeoutMs = isFinite(tArg) ? (tArg < 1000 ? 1000 : (tArg > 20000 ? 20000 : tArg)) : 8000;
var deadline = t0 + timeoutMs, wantProc = mode !== "net", wantNet = mode !== "proc";

var wsh = null;
try { if (typeof Server !== "undefined" && Server.CreateObject) wsh = Server.CreateObject("WScript.Shell"); } catch (e0) {}

function execCmd(cmd) {
  if (!wsh) return { out: "", err: "WScript.Shell unavailable", truncated: false };
  if (new Date().getTime() >= deadline) return { out: "", err: "exec timeout", truncated: false };
  var ex = null, out = "", trunc = false;
  try {
    ex = wsh.Exec("cmd.exe /c " + cmd);
    while (!ex.StdOut.AtEndOfStream) {
      if (new Date().getTime() >= deadline) {
        killExec(ex);
        return { out: "", err: "exec timeout", truncated: true };
      }
      out += ex.StdOut.Read(4096);
      if (out.length >= 262144) { killExec(ex); trunc = true; break; }
    }
    return { out: out, err: "", truncated: trunc };
  } catch (e1) {
    killExec(ex);
    return { out: "", err: (e1 && e1.message) ? ("" + e1.message) : "exec failed", truncated: false };
  }
}

function collectWmiProcs() {
  if (typeof GetObject !== "function" || typeof Enumerator === "undefined") return null;
  try {
    var col = GetObject("winmgmts://./root/cimv2").ExecQuery("SELECT ProcessId,ParentProcessId,Name,WorkingSetSize,CommandLine FROM Win32_Process", "WQL", 48);
    var en = new Enumerator(col), lines = [], totalChars = 0;
    for (; !en.atEnd() && lines.length < 2048 && totalChars < 1048576; en.moveNext()) {
      var it = en.item();
      var memKb = it.WorkingSetSize ? Math.floor(Number(it.WorkingSetSize) / 1024) : 0;
      var cmd = cleanTab(it.CommandLine || "").substring(0, 4096);
      var line = (it.ProcessId || 0) + "\t" + (it.ParentProcessId || 0) + "\t" + memKb + "\t" + cleanTab(it.Name || "") + "\t" + cmd;
      lines.push(line);
      totalChars += line.length + 1;
    }
    return lines.length > 0 ? (lines.join("\n") + "\n") : "";
  } catch (e2) { return null; }
}

var pf = "", nf = "", backend = "win-cmd", procText = "", netText = "", pw = "", nw = "", truncated = false;

if (wantProc) {
  var wmi = collectWmiProcs();
  if (wmi !== null && wmi.length > 0) {
    pf = "wm"; procText = wmi; backend = "win-wmi+netstat";
  } else {
    pf = "wt";
    var pr = execCmd("tasklist /FO CSV /NH");
    procText = pr.out; pw = pr.err;
    if (pr.truncated) truncated = true;
  }
}

if (wantNet) {
  nf = "wn";
  var nr = execCmd("netstat -ano");
  if (nr.truncated) truncated = true;
  if (nr.err.length > 0) nw = nr.err;
  else {
    var rawLines = nr.out.split("\n"), keep = [], i;
    for (i = 0; i < rawLines.length; i++) {
      var line = trimStr(rawLines[i]);
      if (line.indexOf("TCP") === 0 || line.indexOf("UDP") === 0) keep.push(line);
    }
    netText = keep.length > 0 ? (keep.join("\n") + "\n") : "";
  }
}

if (((!wantProc || (!procText.length && pw.length > 0)) && (!wantNet || (!netText.length && nw.length > 0))) && (pw.length > 0 || nw.length > 0)) {
  return fail("collect_failed", pw.length > 0 ? pw : nw);
}

ctx.put("ok", "1");
ctx.put("os", "windows");
ctx.put("pf", pf);
ctx.put("nf", nf);
ctx.put("p", procText);
ctx.put("n", netText);
ctx.put("z", "0");
ctx.put("b", backend);
ctx.put("ms", String(new Date().getTime() - t0));
if (truncated) ctx.put("tr", "1");
if (pw.length > 0) ctx.put("pw", pw);
if (nw.length > 0) ctx.put("nw", nw);
return true;
