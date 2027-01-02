const fs = require('fs');
const path = require('path');
const vm = require('vm');
const crypto = require('crypto');
const vectorPath = process.argv[2] || path.join(__dirname, '..', 'vectors.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'plugin_out_asp.json');
const aspPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'connectors', 'asp', 'NoOneConnector.asp');
const diagPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'diag_sys_info', 'asp', 'diag_sys_info.asp.js');
const portScanPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'port_scan', 'asp', 'port_scan.asp.js');
const portScan58Path = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'port_scan', 'asp', 'port_scan_js58_win.asp.js');
const reconPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'recon', 'asp', 'recon.asp.js');
const recon58Path = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'recon', 'asp', 'recon_js58_win.asp.js');
const procNetPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'proc_net', 'asp', 'proc_net.asp.js');
const procNet58Path = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'proc_net', 'asp', 'proc_net_js58_win.asp.js');
const httpRepPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'http_repeater', 'asp', 'http_repeater.asp.js');
const dbManagerPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'db_manager', 'asp', 'db_manager.asp.js');
const dbInspectorPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'db_inspector', 'asp', 'db_inspector.asp.js');
const portScanCsPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'port_scan', 'dotnet', 'PortScanPlugin.cs');
const reconCsPath = path.join(__dirname, '..', '..', '..', 'runtimes', 'plugins', 'recon', 'dotnet', 'ReconPlugin.cs');
const payloadDir = process.argv[4] || '';
const source = fs.readFileSync(aspPath, 'utf8').match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/)[1];
const diagSource = fs.readFileSync(diagPath, 'utf8');
const portScanSource = fs.readFileSync(portScanPath, 'utf8');
const portScan58Source = fs.readFileSync(portScan58Path, 'utf8');
const reconSource = fs.readFileSync(reconPath, 'utf8');
const recon58Source = fs.readFileSync(recon58Path, 'utf8');
const procNetSource = fs.readFileSync(procNetPath, 'utf8');
const procNet58Source = fs.readFileSync(procNet58Path, 'utf8');
const httpRepSource = fs.readFileSync(httpRepPath, 'utf8');
const dbManagerSource = fs.readFileSync(dbManagerPath, 'utf8');
const dbInspectorSource = fs.readFileSync(dbInspectorPath, 'utf8');
const portScanCsSource = fs.readFileSync(portScanCsPath);
const reconCsSource = fs.readFileSync(reconCsPath);
for (const re of [/\blet\s+/, /\bconst\s+/, /=>/, /\bclass\s+/, /\bBuffer\b/, /\bUint8Array\b/, /\bObject\.keys\b/, /\bArray\.isArray\b/, /\brequire\s*\(/, /\bJSON\b/]) {
  if (re.test(source)) throw new Error('non-ES3 connector construct: ' + re);
  for (const [label, code] of [['diag', diagSource], ['port_scan', portScanSource], ['port_scan_js58', portScan58Source], ['recon', reconSource], ['recon_js58', recon58Source], ['proc_net', procNetSource], ['proc_net_js58', procNet58Source], ['http_repeater', httpRepSource], ['db_manager', dbManagerSource], ['db_inspector', dbInspectorSource]]) {
    if (re.test(code)) throw new Error('non-ES3 ' + label + ' plugin construct: ' + re);
  }
}
const v = JSON.parse(fs.readFileSync(vectorPath, 'utf8'));
const hex = h => Array.from(Buffer.from(h, 'hex'));
const now = v.frames.timestamp_unix;
function makeHost() {
  const env = ['APP_ENV=lab-isolated', 'TEST_DB_SECRET=super-secret-password-999', 'DATABASE_URL=mssql://sa:interopAspPass!@127.0.0.1:1433/aspdb', 'COMPUTERNAME=ASP-LAB-01', 'OS=Windows_NT', 'PROCESSOR_ARCHITECTURE=AMD64', 'OTHER_OPERATIONAL_FLAG=enabled'];
  const serverVars = { SERVER_SOFTWARE: 'Microsoft-IIS/10.0', SERVER_PROTOCOL: 'HTTP/1.1', SERVER_PORT: '80', APPL_PHYSICAL_PATH: 'C:\\inetpub\\wwwroot\\app' };
  const com = {
    'Scripting.FileSystemObject': { GetSpecialFolder: () => 'C:\\Windows\\Temp', Drives: [] },
    'WScript.Network': { ComputerName: 'ASP-LAB-01', UserName: 'IIS_IUSRS' },
    'WScript.Shell': { Environment: () => ({ Item: key => (env.find(x => x.indexOf(key + '=') === 0) || '').substr(key.length + 1), _items: env }) },
    'ADODB.Stream': {}, 'ADODB.Connection': { Version: '6.1', Open() { const err = new Error('Provider cannot be found. It may not be properly installed.'); err.number = -2146824582; throw err; } }, 'MSXML2.ServerXMLHTTP': {},
  };
  function makeWinHttp() {
    let targetPort = 0;
    let reqMethod = 'GET';
    let reqUrl = '';
    const reqHdrs = {};
    return {
      Status: 0,
      StatusText: '',
      ResponseText: '',
      ResponseBody: null,
      SetTimeouts() {},
      setOption() {},
      Option(idx) { return idx === 1 ? reqUrl : null; },
      Open(m, url) {
        reqMethod = String(m || 'GET');
        reqUrl = String(url || '');
        const match = reqUrl.match(/:(\d+)\//);
        targetPort = match ? parseInt(match[1], 10) : 0;
      },
      SetRequestHeader(k, v) { reqHdrs[String(k)] = String(v); },
      Send(body) {
        if (reqUrl.indexOf('/api/echo') >= 0) {
          this.Status = 200;
          this.StatusText = 'OK';
          this.ResponseText = '{"method":"' + reqMethod + '","body":' + (body || '""') + '}';
          this.ResponseBody = Array.from(Buffer.from(this.ResponseText, 'utf8'));
        }
      },
      GetAllResponseHeaders() {
        return 'Content-Type: application/json\r\nX-Echo-Method: ' + reqMethod + '\r\n';
      },
      WaitForResponse() {
        if (targetPort === 80) { this.Status = 200; return true; }
        if (targetPort === 6379) { const err = new Error('invalid http'); err.number = -2147012744; throw err; }
        const err = new Error('cannot connect'); err.number = -2147012867; throw err;
      },
      Abort() {},
    };
  }
  return {
    Enumerator: function (col) { let i = 0; const items = col._items || []; this.atEnd = () => i >= items.length; this.item = () => items[i]; this.moveNext = () => { i++; }; },
    ScriptEngine: () => 'JScript', ScriptEngineMajorVersion: () => 5, ScriptEngineMinorVersion: () => 8, ScriptEngineBuildVersion: () => 16384,
    Server: { ScriptTimeout: 90, MapPath: () => 'C:\\inetpub\\wwwroot\\app', CreateObject: name => { if (name === 'WinHttp.WinHttpRequest.5.1') return makeWinHttp(); if (!com[name]) throw new Error('COM unavailable'); return com[name]; } },
    Request: { ServerVariables: key => serverVars[key] || '', Cookies: { _keys: [] } },
  };
}
const host = makeHost(); vm.createContext(host); vm.runInContext(source, host, { filename: 'NoOneConnector.asp' });
const conn = new host.NoOneConnector(hex(v.keys.psk_hex), hex(v.keys.site_base_id_hex), 'process_mem');
let counter = 0; const responses = {};
function assert(ok, msg) { if (!ok) throw new Error(msg); }
function decodeAspPayload(code, marker) {
  const start = code.indexOf(marker);
  assert(start >= 0, 'ASP payload marker missing: ' + marker);
  const end = code.indexOf('].join("");', start);
  assert(end > start, 'ASP payload terminator missing: ' + marker);
  const parts = [];
  const re = /"([A-Za-z0-9+/=]*)"/g;
  let match;
  const segment = code.slice(start, end);
  while ((match = re.exec(segment)) !== null) parts.push(match[1]);
  return Buffer.from(parts.join(''), 'base64');
}
const portScanPayload = decodeAspPayload(portScanSource, 'function psbPayload() {');
const portScan58Payload = decodeAspPayload(portScan58Source, 'function psbPayload() {');
const reconPayload = decodeAspPayload(reconSource, 'var reconCsB64 = [');
const recon58Payload = decodeAspPayload(recon58Source, 'var reconCsB64 = [');
assert(portScanPayload.equals(portScanCsSource), 'ASP port_scan payload drift from plugins/port_scan/dotnet/PortScanPlugin.cs');
assert(portScan58Payload.equals(portScanCsSource), 'ASP JS58 port_scan payload drift from plugins/port_scan/dotnet/PortScanPlugin.cs');
assert(reconPayload.equals(reconCsSource), 'ASP recon payload drift from plugins/recon/dotnet/ReconPlugin.cs');
assert(recon58Payload.equals(reconCsSource), 'ASP JS58 recon payload drift from plugins/recon/dotnet/ReconPlugin.cs');
if (payloadDir) {
  fs.mkdirSync(payloadDir, { recursive: true });
  fs.writeFileSync(path.join(payloadDir, 'PortScanPlugin.cs'), portScanPayload);
  fs.writeFileSync(path.join(payloadDir, 'ReconPlugin.cs'), reconPayload);
}
for (const [label, code] of [['port_scan', portScanSource], ['port_scan_js58', portScan58Source]]) {
  for (const field of ['h', 'op', 'gb', 'fp', 'ud', 'bt', 'bb', 'up', 'uh', 'ut', 'um', 'eh']) {
    assert(code.indexOf('\\"' + field + '\\":') >= 0, label + ' missing bridge arg field ' + field);
  }
  assert(code.indexOf('psbCallBridge("_port_scan_enhance", psbArgs)') >= 0, label + ' missing enhance bridge call');
  assert(code.indexOf('ctx.putBytes("u"') >= 0, label + ' missing responded UDP output');
}
for (const [label, code] of [['recon', reconSource], ['recon_js58', recon58Source]]) {
  assert(code.indexOf('var reconArgKeys = ["a", "n", "rt", "s", "sp", "t", "ns", "c", "h", "p", "ph", "m", "rr", "er", "rm"];') >= 0, label + ' missing recon arg key mapping');
  assert(code.indexOf('reconCallBridge("", reconArgsText)') >= 0, label + ' missing recon bridge call');
  assert(code.indexOf('ctx.put("result", reconBridge.map["result"] || "")') >= 0, label + ' missing recon result mapping');
}
function call(req, name) {
  counter++;
  const plain = host.nnepEncodeMap(req), trace = []; for (let i = 0; i < 12; i++) trace.push((counter + i) & 255);
  const nonce = [0, 0, 0, 0]; host.nnepWriteBE32(nonce, 0, now); for (let i = 0; i < 8; i++) nonce.push((counter + i + 1) & 255);
  const outer = []; for (let i = 0; i < 12; i++) outer.push((counter * 17 + i + 3) & 255);
  const n = plain.length;
  const h = conn.magic.concat([0x50, 0, 4, (n >>> 16) & 255, (n >>> 8) & 255, n & 255], conn.endpointID, nonce, trace);
  const inner = h.concat(plain);
  const aad = host.nnepBuildAAD(0x50, 0, 4, inner.length, outer);
  const ct = host.nnepChaCha20Xor(conn.c2eEncKey, 1, outer, inner);
  const wire = outer.concat(ct, host.nnepHmacSha256(conn.c2eMacKey, aad.concat(ct)).slice(0, 16));
  const resp = conn.handleInboundFrame(wire, now); assert(resp && resp.length >= 76, 'rejected ' + name);
  const rOuter = resp.slice(0, 12), rCt = resp.slice(12, -16);
  const rAad = host.nnepBuildAAD(0x50, 1, 4, rCt.length, rOuter);
  const expect = host.nnepHmacSha256(conn.e2cMacKey, rAad.concat(rCt)).slice(0, 16);
  assert(host.nnepConstEq(expect, resp.slice(-16)), 'E2C tag ' + name);
  const rInner = host.nnepChaCha20Xor(conn.e2cEncKey, 1, rOuter, rCt);
  const out = host.nnepDecodeMap(rInner.slice(48));
  assert(out && host.nnepGetStr(out, 'status') === 'ok', name + ': ' + host.nnepGetStr(out, 'error') + ' ' + host.nnepGetStr(out, 'error_detail'));
  responses[name] = Buffer.from(resp).toString('hex'); return out;
}
let first = call({ op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', payload: host.nnepStringBytes(diagSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(diagSource))), cache: true, args: { scope: 'basic', options: { include_env: true } } }, 'diag_stage_exec');
assert(host.nnepGetStr(first, 'cache_hit') === '0', 'cold cache hit');
const snapText = host.nnepGetStr(host.nnepGet(first, 'data'), 'data');
const snapshot = JSON.parse(snapText);
assert(snapshot.runtime.language === 'asp' && snapshot.meta === undefined, 'diagnostic runtime mismatch');
assert(snapshot.env.APP_ENV === 'lab-isolated' && snapshot.env.TEST_DB_SECRET === 'super-secret-password-999' && snapshot.env.OTHER_OPERATIONAL_FLAG === 'enabled', 'diagnostic environment mismatch');
const second = call({ op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', args: { scope: 'custom', sections: ['process', 'memory'], nested: { flag: true } } }, 'diag_cached_nested');
assert(host.nnepGetStr(second, 'cache_hit') === '1', 'cached execution missed');
const secondCacheFalse = call({ op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', cache: false, args: { scope: 'custom', sections: ['process', 'memory'], nested: { flag: true } } }, 'diag_cached_false');
assert(host.nnepGetStr(secondCacheFalse, 'cache_hit') === '1', 'cached execution with cache=false missed');
const custom = JSON.parse(host.nnepGetStr(host.nnepGet(second, 'data'), 'data'));
assert(custom.process && custom.memory && !custom.env, 'custom scope failed');
const env = call({ op: 'api.call', method: 'sys.env_probe', args: { detail: { names: ['APP_ENV'], deep: [1, 2, 3] } } }, 'env_probe');
assert(host.nnepGetStr(host.nnepGet(host.nnepGet(env, 'data'), 'env'), 'APP_ENV') === 'lab-isolated', 'sys.env_probe failed');
const list = call({ op: 'plugin_list' }, 'plugin_list');
assert(host.nnepGet(list, 'plugins').length === 1 && host.nnepGet(list, 'plugin_details')[0].k_hits >= 1, 'plugin list failed');
const unload = call({ op: 'plugin_unload', plugin_id: '*' }, 'unload_all');
assert(host.nnepGet(unload, 'unloaded') === 1, 'unload failed');
const packedAspPorts = host.nnepBin([0, 80, 24, 235, 253, 233]);
const psRes = call({ op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: host.nnepStringBytes(portScanSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(portScanSource))), cache: true, args: { ip: '127.0.0.1', p: packedAspPorts, t: 500, c: 8 } }, 'port_scan_exec');
const psData = host.nnepGet(psRes, 'data');
assert(host.nnepGetStr(psData, 'ok') === '1' && host.nnepGetStr(psData, 'b') === 'winhttp' && host.nnepGetStr(psData, 'n') === '3', 'asp port_scan status mismatch');
const psOpen = host.nnepGet(psData, 'o');
assert(psOpen && psOpen.length === 4 && ((psOpen[0] << 8) | psOpen[1]) === 80 && ((psOpen[2] << 8) | psOpen[3]) === 6379, 'asp port_scan open ports mismatch');
const unload2 = call({ op: 'plugin_unload', plugin_id: '*' }, 'unload_port_scan');
const reconRes = call({ op: 'plugin_exec', plugin_id: 'net.recon', plugin_ver: '1.0.0', payload: host.nnepStringBytes(reconSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(reconSource))), cache: true, args: { a: 'udp_probe', h: '127.0.0.1', p: 1, ph: '00ff', t: 200, m: 256 } }, 'recon_exec');
const reconData = host.nnepGet(reconRes, 'data');
assert(host.nnepGetStr(reconData, 'ok') === '0' && host.nnepGetStr(reconData, 'error_code') === 'com_unavailable', 'asp net.recon expected com_unavailable without Windows COM: ' + host.nnepGetStr(reconData, 'error_code'));
const reconUnload = call({ op: 'plugin_unload', plugin_id: 'net.recon' }, 'recon_unload');
assert(host.nnepGet(reconUnload, 'unloaded') === 1, 'asp net.recon unload failed');
assert(host.nnepGet(unload2, 'unloaded') === 1, 'unload port_scan failed');
const ps58Res = call({ op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: host.nnepStringBytes(portScan58Source), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(portScan58Source))), cache: false, args: { ip: '127.0.0.1', p: packedAspPorts, t: 500, c: 8 } }, 'port_scan_js58_exec');
const ps58Data = host.nnepGet(ps58Res, 'data');
const ps58Open = host.nnepGet(ps58Data, 'o');
assert(host.nnepGetStr(ps58Data, 'ok') === '1' && ps58Open && ps58Open.length === 4 && ((ps58Open[0] << 8) | ps58Open[1]) === 80 && ((ps58Open[2] << 8) | ps58Open[3]) === 6379, 'jscript58 port_scan mismatch');
const psEnhRes = call({ op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: host.nnepStringBytes(portScanSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(portScanSource))), cache: false, args: { ip: '127.0.0.1', p: packedAspPorts, t: 500, c: 8, gb: '1', fp: '1', ud: '1', bt: '500', bb: '512', up: packedAspPorts, uh: '6869', ut: '200', um: '512', eh: '2000' } }, 'port_scan_enhance_com_unavailable');
const psEnhData = host.nnepGet(psEnhRes, 'data');
assert(host.nnepGetStr(psEnhData, 'ok') === '0' && host.nnepGetStr(psEnhData, 'error_code') === 'com_unavailable', 'asp port_scan enhanced expected com_unavailable: ' + host.nnepGetStr(psEnhData, 'error_code'));
const ps58EnhRes = call({ op: 'plugin_exec', plugin_id: 'net.port_scan', plugin_ver: '1.0.0', payload: host.nnepStringBytes(portScan58Source), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(portScan58Source))), cache: false, args: { ip: '127.0.0.1', p: packedAspPorts, t: 500, c: 8, gb: '1', fp: '1', ud: '1', bt: '500', bb: '512', up: packedAspPorts, uh: '6869', ut: '200', um: '512', eh: '2000' } }, 'port_scan_js58_enhance_com_unavailable');
const ps58EnhData = host.nnepGet(ps58EnhRes, 'data');
assert(host.nnepGetStr(ps58EnhData, 'ok') === '0' && host.nnepGetStr(ps58EnhData, 'error_code') === 'com_unavailable', 'jscript58 port_scan enhanced expected com_unavailable: ' + host.nnepGetStr(ps58EnhData, 'error_code'));
const recon58Res = call({ op: 'plugin_exec', plugin_id: 'net.recon', plugin_ver: '1.0.0', payload: host.nnepStringBytes(recon58Source), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(recon58Source))), cache: false, args: { a: 'smb_probe', h: '127.0.0.1', p: 445, t: 200 } }, 'recon_js58_com_unavailable');
const recon58Data = host.nnepGet(recon58Res, 'data');
assert(host.nnepGetStr(recon58Data, 'ok') === '0' && host.nnepGetStr(recon58Data, 'error_code') === 'com_unavailable', 'jscript58 net.recon expected com_unavailable: ' + host.nnepGetStr(recon58Data, 'error_code'));
const hrRes = call({ op: 'plugin_exec', plugin_id: 'net.http_repeater', plugin_ver: '1.0.0', payload: host.nnepStringBytes(httpRepSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(httpRepSource))), cache: false, args: { m: 'PATCH', u: 'http://127.0.0.1:8080/api/echo', h: 'Content-Type: application/json\r\n', b: host.nnepStringBytes('{"hello":"asp"}'), t: 5000 } }, 'http_repeater_exec');
const hrData = host.nnepGet(hrRes, 'data');
assert(host.nnepGetStr(hrData, 'ok') === '1' && host.nnepGetStr(hrData, 'sc') === '200' && host.nnepGetStr(hrData, 'rh').indexOf('X-Echo-Method: PATCH') >= 0, 'asp http_repeater mismatch');
const hrRb = Buffer.from(host.nnepGet(hrData, 'rb')).toString('utf8');
assert(hrRb.indexOf('asp') >= 0, 'asp http_repeater body mismatch: ' + hrRb);
const dbHelloRes = call({ op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', payload: host.nnepStringBytes(dbManagerSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(dbManagerSource))), cache: true, args: { a: 'hello' } }, 'db_hello');
const dbHelloData = host.nnepGet(dbHelloRes, 'data');
assert(host.nnepGetStr(dbHelloData, 'ok') === '1' && host.nnepGetStr(dbHelloData, 'mode') === 'stateless', 'asp db.manager hello status mismatch');
const dbHelloObj = JSON.parse(Buffer.from(host.nnepGet(dbHelloData, 'rj')).toString('utf8'));
assert(dbHelloObj.kind === 'hello' && dbHelloObj.runtime.language === 'asp', 'asp db.manager hello payload mismatch');
const dbDriversRes = call({ op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', args: { a: 'drivers' } }, 'db_drivers');
const dbDriversData = host.nnepGet(dbDriversRes, 'data');
assert(host.nnepGetStr(dbDriversData, 'ok') === '1', 'asp db.manager drivers failed');
const dbDriversObj = JSON.parse(Buffer.from(host.nnepGet(dbDriversData, 'rj')).toString('utf8'));
assert(dbDriversObj.kind === 'drivers' && Array.isArray(dbDriversObj.candidates), 'asp db.manager drivers payload mismatch');
const dbBadRes = call({ op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', args: { a: 'unknown_action' } }, 'db_unknown_action');
const dbBadData = host.nnepGet(dbBadRes, 'data');
assert(host.nnepGetStr(dbBadData, 'ok') === '0' && host.nnepGetStr(dbBadData, 'error_code') === 'invalid_argument', 'asp db.manager unknown action mismatch');
const dbMissingRes = call({ op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', args: { a: 'test', c: { engine: 'sqlserver', connstr: 'Provider=NonExistentProvider;Data Source=127.0.0.1;' } } }, 'db_provider_missing');
const dbMissingData = host.nnepGet(dbMissingRes, 'data');
assert(host.nnepGetStr(dbMissingData, 'ok') === '0' && host.nnepGetStr(dbMissingData, 'error_code') === 'provider_missing', 'asp db.manager missing provider mismatch: ' + host.nnepGetStr(dbMissingData, 'error_code'));
const dbCloseRes = call({ op: 'plugin_exec', plugin_id: 'db.manager', plugin_ver: '1.0.0', args: { a: 'close' } }, 'db_close');
assert(host.nnepGetStr(host.nnepGet(dbCloseRes, 'data'), 'ok') === '1', 'asp db.manager close failed');
const dbUnloadRes = call({ op: 'plugin_unload', plugin_id: 'db.manager' }, 'db_unload');
assert(host.nnepGet(dbUnloadRes, 'unloaded') === 1, 'asp db.manager unload failed');
const dbInspRes = call({ op: 'plugin_exec', plugin_id: 'db.inspector', plugin_ver: '1.0.0', payload: host.nnepStringBytes(dbInspectorSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(dbInspectorSource))), cache: true, args: { a: 'inspect' } }, 'db_inspector');
const dbInspData = host.nnepGet(dbInspRes, 'data');
assert(host.nnepGetStr(dbInspData, 'ok') === '1' || host.nnepGetStr(dbInspData, 'ok') === 'true', 'asp db.inspector failed');
const dbInspPayload = host.nnepGet(dbInspData, 'rj') || host.nnepGet(dbInspData, 'd');
const dbInspText = Array.isArray(dbInspPayload) ? Buffer.from(dbInspPayload).toString('utf8') : String(dbInspPayload || '');
const dbInspObj = JSON.parse(dbInspText);
assert(dbInspObj.kind === 'site_db_inspection' && dbInspObj.runtime.language === 'asp', 'asp db.inspector payload mismatch');
assert(dbInspText.indexOf('interopAspPass!') >= 0, 'asp db.inspector omitted plaintext credential');
const dbInspUnloadRes = call({ op: 'plugin_unload', plugin_id: 'db.inspector' }, 'db_inspector_unload');
assert(host.nnepGet(dbInspUnloadRes, 'unloaded') === 1, 'asp db.inspector unload failed');
const ephHost = makeHost(); vm.createContext(ephHost); vm.runInContext(source, ephHost);
const eph = new ephHost.NoOneConnector(hex(v.keys.psk_hex), hex(v.keys.site_base_id_hex), 'ephemeral');
assert(eph.cacheMode === 'ephemeral', 'ephemeral cache mode missing');
if (!fs.existsSync(path.dirname(outPath))) fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, JSON.stringify({ runtime_name: 'Classic ASP JScript NNEP/4.0', responses }, null, 2));
console.log('Verified Classic ASP real diagnostic plugin, nested NTLV args, sys.env_probe, ASP payload sync and cache lifecycle (' + Object.keys(responses).length + ' calls)');
require('./verify_review_regressions.js');
