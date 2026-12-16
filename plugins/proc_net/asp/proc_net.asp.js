// NoOne Process & Port Collector Plugin (sys.proc_net v1.0.0) for Classic ASP (Strict ES3 JScript).
// Collects Windows processes (WMI / tasklist) and network ports (netstat -ano) with minimal overhead.

if (action === "close") { return true; }
if (action !== "exec") { return false; }

function argStr(k, d) { var v = ctx.getStr(k); return (v !== null && v.length > 0) ? v : d; }
function trimStr(s) { return s ? ("" + s).replace(/^\s+|\s+$/g, "") : ""; }
function cleanTab(s) { return s ? ("" + s).replace(/[\t\r\n]+/g, " ") : ""; }
function fail(code, msg) { ctx.put("ok", "0"); ctx.put("error_code", code); ctx.put("error_message", msg || code); return true; }

var t0 = new Date().getTime();
var mode = trimStr(argStr("m", "all")).toLowerCase();
if (mode !== "proc" && mode !== "net") mode = "all";
var wantProc = (mode !== "net");
var wantNet = (mode !== "proc");

var wsh = null;
try { if (typeof Server !== "undefined" && Server.CreateObject) wsh = Server.CreateObject("WScript.Shell"); } catch (e0) {}

function execCmd(cmd) {
    if (!wsh) return { out: "", err: "WScript.Shell unavailable" };
    try {
        var ex = wsh.Exec("cmd.exe /c " + cmd);
        var out = "";
        while (!ex.StdOut.AtEndOfStream) {
            out += ex.StdOut.Read(4096);
            if (out.length >= 262144) break;
        }
        return { out: out, err: "" };
    } catch (e1) {
        return { out: "", err: (e1 && e1.message) ? ("" + e1.message) : "exec failed" };
    }
}

function collectWmiProcs() {
    if (typeof GetObject !== "function" || typeof Enumerator === "undefined") return null;
    try {
        var svc = GetObject("winmgmts://./root/cimv2");
        var col = svc.ExecQuery("SELECT ProcessId,ParentProcessId,Name,WorkingSetSize,CommandLine FROM Win32_Process");
        var en = new Enumerator(col), lines = [], cnt = 0, totalChars = 0;
        for (; !en.atEnd() && cnt < 2048 && totalChars < 1048576; en.moveNext()) {
            var it = en.item();
            var pid = it.ProcessId || 0;
            var ppid = it.ParentProcessId || 0;
            var memKb = it.WorkingSetSize ? Math.floor(Number(it.WorkingSetSize) / 1024) : 0;
            var name = cleanTab(it.Name || "");
            var cmd = cleanTab(it.CommandLine || "");
            if (cmd.length > 4096) cmd = cmd.substring(0, 4096);
            var line = pid + "\t" + ppid + "\t" + memKb + "\t" + name + "\t" + cmd;
            lines.push(line);
            totalChars += line.length + 1;
            cnt++;
        }
        return lines.length > 0 ? (lines.join("\n") + "\n") : "";
    } catch (e2) {
        return null;
    }
}

var pf = "", nf = "", backend = "win-cmd";
var procText = "", netText = "", pw = "", nw = "";

if (wantProc) {
    var wmi = collectWmiProcs();
    if (wmi !== null && wmi.length > 0) {
        pf = "wm";
        procText = wmi;
        backend = "win-wmi+netstat";
    } else {
        pf = "wt";
        var pr = execCmd("tasklist /FO CSV /NH");
        procText = pr.out;
        pw = pr.err;
    }
}

if (wantNet) {
    nf = "wn";
    var nr = execCmd("netstat -ano");
    if (nr.err.length > 0) {
        nw = nr.err;
    } else {
        var rawLines = nr.out.split("\n"), keep = [], i;
        for (i = 0; i < rawLines.length; i++) {
            var l = trimStr(rawLines[i]);
            if (l.indexOf("TCP") === 0 || l.indexOf("UDP") === 0) keep.push(l);
        }
        netText = keep.length > 0 ? (keep.join("\n") + "\n") : "";
    }
}

if ((wantProc && procText.length === 0 && pw.length > 0) && (!wantNet || (netText.length === 0 && nw.length > 0))) {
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
if (pw.length > 0) ctx.put("pw", pw);
if (nw.length > 0) ctx.put("nw", nw);
return true;
