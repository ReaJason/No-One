'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');
const { spawnSync } = require('child_process');

const root = path.join(__dirname, '..', '..', '..');
const portScanDll = process.argv[2] ? path.resolve(process.argv[2]) : '';
const reconDll = process.argv[3] ? path.resolve(process.argv[3]) : '';
const cliDll = process.argv[4] ? path.resolve(process.argv[4]) : '';
let fixtureConfigPath = process.argv[5] || '';
if (!fixtureConfigPath) {
  for (const key of Object.keys(process.env)) {
    if (key.endsWith('_NET_FIXTURE_CONFIG') && process.env[key]) {
      fixtureConfigPath = process.env[key];
      break;
    }
  }
}
if (!portScanDll || !reconDll || !cliDll || !fs.existsSync(portScanDll) || !fs.existsSync(reconDll) || !fs.existsSync(cliDll)) {
  throw new Error('usage: verify_bridge_fixture.js <port-scan-bridge.dll> <recon-bridge.dll> <bridge-cli.dll> <fixture-config.json>');
}
if (!fixtureConfigPath || !fs.existsSync(fixtureConfigPath)) throw new Error('network fixture config is unavailable');
const fixture = JSON.parse(fs.readFileSync(fixtureConfigPath, 'utf8'));
const fixtureHost = fixture.host;
const dotnetBin = process.env.DOTNET_BIN || 'dotnet';

const portScanScripts = [
  ['port_scan', fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'port_scan', 'asp', 'port_scan.asp.js'), 'utf8')],
  ['port_scan_js58', fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'port_scan', 'asp', 'port_scan_js58_win.asp.js'), 'utf8')]
];
const reconScripts = [
  ['recon', fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'recon', 'asp', 'recon.asp.js'), 'utf8')],
  ['recon_js58', fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'recon', 'asp', 'recon_js58_win.asp.js'), 'utf8')]
];
const portScanCs = fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'port_scan', 'dotnet', 'PortScanPlugin.cs'));
const reconCs = fs.readFileSync(path.join(root, 'runtimes', 'plugins', 'recon', 'dotnet', 'ReconPlugin.cs'));

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

function packPorts(ports) {
  const out = [];
  for (const port of ports) {
    out.push((port >>> 8) & 255);
    out.push(port & 255);
  }
  out._bin = true;
  return out;
}

function unpackPorts(bytes) {
  const out = [];
  if (!bytes) return out;
  for (let i = 0; i + 1 < bytes.length; i += 2) out.push(((bytes[i] & 255) << 8) | (bytes[i + 1] & 255));
  return out;
}

function samePorts(a, b) {
  const x = a.slice().sort((m, n) => m - n);
  const y = b.slice().sort((m, n) => m - n);
  return x.length === y.length && x.every((v, i) => v === y[i]);
}

function decodeSingleQuoted(raw) {
  return raw.replace(/''/g, "'");
}

function makeStream(files) {
  let data = '';
  return {
    Type: 2,
    Charset: 'utf-8',
    Open() { data = ''; },
    WriteText(text) { data = String(text); },
    SaveToFile(file, mode) { files.set(String(file), data); },
    LoadFromFile(file) {
      const key = String(file);
      if (!files.has(key)) throw new Error('missing stream file ' + key);
      data = files.get(key);
    },
    ReadText() { return data; },
    Close() {}
  };
}

function createBridgeState(pluginDll, expectedSource, label) {
  const files = new Map();
  const calls = [];
  let validatedPayload = false;

  function runEncoded(encoded) {
    const ps = Buffer.from(encoded, 'base64').toString('utf16le');
    const reads = [];
    const readRe = /ReadAllText\('((?:[^']|'')*)'/g;
    let match;
    while ((match = readRe.exec(ps)) !== null) reads.push(decodeSingleQuoted(match[1]));
    const writeRe = /WriteAllText\('((?:[^']|'')*)',\$r,/g;
    const writes = [];
    while ((match = writeRe.exec(ps)) !== null) writes.push(decodeSingleQuoted(match[1]));
    const actionRe = /\[ReconBridge\]::Run\('((?:[^']|'')*)',\$a\)/;
    const actionMatch = actionRe.exec(ps);
    assert(reads.length >= 2, label + ' bridge script missing file reads');
    assert(writes.length >= 1, label + ' bridge script missing output write');
    assert(actionMatch !== null, label + ' bridge script missing ReconBridge action');
    const csPath = reads[0];
    const inPath = reads[1];
    const outPath = writes[0];
    assert(files.has(csPath), label + ' bridge payload file missing');
    assert(files.has(inPath), label + ' bridge args file missing');
    if (!validatedPayload) {
      const csText = files.get(csPath);
      const decoded = Buffer.from(csText.replace(/\s+/g, ''), 'base64');
      assert(decoded.equals(expectedSource), label + ' ASP bridge executed payload drifted from dotnet source');
      validatedPayload = true;
    }
    const argsText = files.get(inPath);
    const action = decodeSingleQuoted(actionMatch[1]);
    const result = spawnSync(dotnetBin, [cliDll, pluginDll, action, '-'], {
      input: argsText,
      encoding: 'utf8',
      maxBuffer: 32 * 1024 * 1024,
      timeout: 60000
    });
    if (result.error) throw new Error(label + ' bridge cli spawn failed: ' + result.error.message);
    if (result.status !== 0) throw new Error(label + ' bridge cli exit ' + result.status + ': ' + String(result.stderr || '').trim());
    assert(typeof result.stdout === 'string' && result.stdout.length > 0, label + ' bridge cli returned empty output');
    files.set(outPath, result.stdout);
    calls.push({ action, argsText, result: result.stdout });
    return 0;
  }

  return { files, calls, runEncoded };
}

function makeClientObject(name, openPorts, xmlMode) {
  const openSet = new Set(openPorts);
  function makeWinHttp() {
    let targetPort = 0;
    return {
      Status: 0,
      status: 0,
      readyState: 0,
      SetTimeouts() {},
      setTimeouts() {},
      setOption() {},
      Open(method, url) {
        const m = /:(\d+)(?:\/|$)/.exec(String(url || ''));
        targetPort = m ? parseInt(m[1], 10) : 0;
      },
      open(method, url) { this.Open(method, url); },
      SetRequestHeader() {},
      Send() {},
      send() {},
      WaitForResponse() {
        this.readyState = 4;
        const value = openSet.has(targetPort) ? 200 : 0;
        this.Status = value;
        this.status = value;
        return true;
      },
      waitForResponse() { return this.WaitForResponse(); },
      Abort() {},
      abort() {}
    };
  }
  if (name === 'WinHttp.WinHttpRequest.5.1') {
    if (xmlMode) throw new Error('WinHttp unavailable in XML mode');
    return makeWinHttp();
  }
  if (name === 'MSXML2.ServerXMLHTTP.6.0' || name === 'MSXML2.ServerXMLHTTP') {
    return makeWinHttp();
  }
  return null;
}

function makePluginRunner(options) {
  const bridge = createBridgeState(options.dllPath, options.expectedSource, options.label);
  const openPorts = options.openPorts || [];
  const sandbox = {
    Server: {
      CreateObject(name) {
        if (name === 'WScript.Shell') {
          return {
            Run(command) {
              const encoded = /-EncodedCommand\s+([A-Za-z0-9+/=]+)/.exec(String(command || ''));
              if (!encoded) throw new Error('missing encoded command');
              return bridge.runEncoded(encoded[1]);
            }
          };
        }
        if (name === 'Scripting.FileSystemObject') {
          return {
            GetSpecialFolder() { return 'C:\\Temp'; },
            DeleteFile(file) { bridge.files.delete(String(file)); }
          };
        }
        if (name === 'ADODB.Stream') return makeStream(bridge.files);
        const client = makeClientObject(name, openPorts, options.xmlMode === true);
        if (client) return client;
        throw new Error('COM unavailable: ' + name);
      }
    }
  };
  vm.createContext(sandbox);
  const factory = vm.runInContext('(function(action, ctx) {\n' + options.source + '\n})', sandbox, { filename: options.label });
  return function invoke(args) {
    const map = Object.create(null);
    for (const key of Object.keys(args)) {
      const value = args[key];
      if (value && value._bin === true) map[key] = value;
      else if (value !== null && value !== undefined) map[key] = String(value);
    }
    const out = Object.create(null);
    const outBin = Object.create(null);
    const ctx = {
      getStr(key) {
        const value = map[key];
        return value === undefined || value === null ? null : String(value);
      },
      get(key) {
        const value = map[key];
        return value === undefined ? null : value;
      },
      put(key, value) { out[key] = String(value); },
      putBytes(key, bytes) { outBin[key] = Array.from(bytes); }
    };
    const returned = factory('exec', ctx);
    return { returned, out, outBin, calls: bridge.calls };
  };
}

function assertEnhancedOutput(result, openPorts, label) {
  assert(result.returned === true, label + ' plugin did not return true');
  assert(result.out.ok === '1', label + ' plugin failed: ' + result.out.error_code + ':' + result.out.error_message);
  const banners = JSON.parse(result.out.bn);
  const fingerprints = JSON.parse(result.out.fp);
  const udpResults = JSON.parse(result.out.ur);
  assert(banners.length === 4, label + ' banner count ' + banners.length);
  assert(fingerprints.length === 4, label + ' fingerprint count ' + fingerprints.length);
  assert(udpResults.length === 2, label + ' udp result count ' + udpResults.length);
  const sortedOpen = openPorts.slice().sort((a, b) => a - b);
  for (let i = 0; i < banners.length; i++) {
    const b = banners[i];
    assert(b.port === sortedOpen[i], label + ' banner port order mismatch: ' + JSON.stringify(b.port));
    assert(typeof b.banner === 'string' && b.banner.length > 0, label + ' banner text missing');
    assert(typeof b.raw_hex === 'string' && b.raw_hex.length > 0, label + ' banner raw_hex missing');
    if (b.port === fixture.http_banner_port) assert(b.banner.indexOf('Server: nginx/1.25.0') >= 0, label + ' http banner mismatch');
    if (b.port === fixture.ssh_banner_port) assert(b.banner.indexOf('SSH-2.0-OpenSSH_9.6p1') === 0, label + ' ssh banner mismatch');
    if (b.port === fixture.mysql_banner_port) assert(b.raw_hex.indexOf(Buffer.from(fixture.mysql_version).toString('hex')) >= 0, label + ' mysql banner mismatch');
    if (b.port === fixture.redis_banner_port) assert(b.banner.indexOf('redis_version:7.2.4') >= 0, label + ' redis banner mismatch');
  }
  const expectedFp = {};
  expectedFp[fixture.http_banner_port] = { service: 'http', product: 'nginx', version: '1.25.0' };
  expectedFp[fixture.ssh_banner_port] = { service: 'ssh', product: 'OpenSSH', version: '9.6p1' };
  expectedFp[fixture.mysql_banner_port] = { service: 'mysql', product: 'MySQL', version: fixture.mysql_version };
  expectedFp[fixture.redis_banner_port] = { service: 'redis', product: 'Redis', version: '7.2.4' };
  for (const fp of fingerprints) {
    const want = expectedFp[fp.port];
    assert(want, label + ' unexpected fingerprint port ' + fp.port);
    assert(fp.service === want.service && fp.product === want.product && fp.version === want.version && fp.confidence === 'high', label + ' fingerprint mismatch ' + JSON.stringify(fp));
  }
  const echoRes = udpResults.find(item => item.port === fixture.udp_echo_port);
  const silentRes = udpResults.find(item => item.port === fixture.udp_silent_port);
  assert(echoRes && silentRes, label + ' udp probe results missing ports');
  assert(echoRes.status === 'responded' && echoRes.sent_hex === '68656c6c6f' && echoRes.response_hex === '6563686f3a68656c6c6f' && echoRes.response_bytes === 10, label + ' udp echo result mismatch ' + JSON.stringify(echoRes));
  assert(echoRes.response_text === 'echo:hello', label + ' udp echo text mismatch ' + JSON.stringify(echoRes));
  assert(silentRes.status === 'no_response' && silentRes.error_code === 'timeout', label + ' udp silent result mismatch ' + JSON.stringify(silentRes));
  assert(result.outBin.u !== undefined, label + ' responded UDP port field u missing');
  assert(samePorts(unpackPorts(result.outBin.u), [fixture.udp_echo_port]), label + ' responded UDP port mismatch ' + JSON.stringify(unpackPorts(result.outBin.u)));
}

function runPortScanChecks(source, label, xmlMode) {
  const openPorts = [fixture.http_banner_port, fixture.ssh_banner_port, fixture.mysql_banner_port, fixture.redis_banner_port].sort((a, b) => a - b);
  const scanPorts = openPorts.concat([fixture.closed_tcp_port]);
  const runner = makePluginRunner({
    source,
    label,
    dllPath: portScanDll,
    expectedSource: portScanCs,
    openPorts,
    xmlMode
  });
  const full = runner({
    ip: fixtureHost,
    p: packPorts(scanPorts),
    t: '800',
    c: '16',
    eh: '5000',
    gb: '1',
    fp: '1',
    ud: '1',
    bt: '1000',
    bb: '2048',
    up: packPorts([fixture.udp_echo_port, fixture.udp_silent_port]),
    uh: '68656c6c6f',
    ut: '300',
    um: '4096'
  });
  assert(full.calls.length === 1 && full.calls[0].action === '_port_scan_enhance', label + ' bridge action mismatch');
  assert(full.out.ok === '1', label + ' enhanced scan failed: ' + full.out.error_code + ':' + full.out.error_message);
  assert(full.out.n === String(scanPorts.length), label + ' scanned port count mismatch: ' + full.out.n);
  assert(unpackPorts(full.outBin.o).length === 4, label + ' open port output count mismatch');
  assert(samePorts(unpackPorts(full.outBin.o), openPorts), label + ' open ports mismatch');
  assertEnhancedOutput(full, openPorts, label);

  const limitRunner = makePluginRunner({
    source,
    label: label + '_limit',
    dllPath: portScanDll,
    expectedSource: portScanCs,
    openPorts: [fixture.http_banner_port],
    xmlMode
  });
  const limited = limitRunner({
    ip: fixtureHost,
    p: packPorts([fixture.http_banner_port]),
    t: '500',
    c: '4',
    eh: '1500',
    gb: '1',
    fp: '0',
    ud: '0',
    bt: '500',
    bb: '64',
    up: packPorts([]),
    uh: '',
    ut: '300',
    um: '4096'
  });
  assert(limited.out.ok === '1', label + ' banner limit scan failed: ' + limited.out.error_code + ':' + limited.out.error_message);
  const limitedBanners = JSON.parse(limited.out.bn);
  assert(limitedBanners.length === 1 && limitedBanners[0].bytes_read === 64 && limitedBanners[0].raw_hex.length === 128, label + ' banner max bytes mismatch ' + JSON.stringify(limitedBanners));

  const udpOffRunner = makePluginRunner({
    source,
    label: label + '_udp_off',
    dllPath: portScanDll,
    expectedSource: portScanCs,
    openPorts: [fixture.http_banner_port]
  });
  const udpOff = udpOffRunner({
    ip: fixtureHost,
    p: packPorts([fixture.http_banner_port]),
    t: '500',
    c: '4',
    eh: '1500',
    gb: '1',
    fp: '0',
    ud: '0',
    bt: '500',
    bb: '2048',
    up: packPorts([fixture.udp_echo_port]),
    uh: 'zz',
    ut: '300',
    um: '4096'
  });
  assert(udpOff.out.ok === '1', label + ' udp disabled scan failed: ' + udpOff.out.error_code + ':' + udpOff.out.error_message);
  assert(JSON.parse(udpOff.out.bn).length === 1 && JSON.parse(udpOff.out.fp).length === 0 && JSON.parse(udpOff.out.ur).length === 0, label + ' udp disabled output mismatch');
  assert(udpOff.outBin.u && udpOff.outBin.u.length === 0, label + ' udp disabled responded port mismatch');

  const badRunner = makePluginRunner({
    source,
    label: label + '_badhex',
    dllPath: portScanDll,
    expectedSource: portScanCs,
    openPorts: []
  });
  const bad = badRunner({
    ip: fixtureHost,
    p: packPorts([fixture.closed_tcp_port]),
    t: '500',
    c: '4',
    eh: '1500',
    gb: '0',
    fp: '0',
    ud: '1',
    up: packPorts([fixture.udp_echo_port]),
    uh: 'zz',
    ut: '300',
    um: '4096'
  });
  assert(bad.out.ok === '0' && bad.out.error_code === 'invalid_udp_payload', label + ' bad hex mapping mismatch: ' + bad.out.ok + ':' + bad.out.error_code);

  const emptyRunner = makePluginRunner({
    source,
    label: label + '_empty_udp',
    dllPath: portScanDll,
    expectedSource: portScanCs,
    openPorts: []
  });
  const empty = emptyRunner({
    ip: fixtureHost,
    p: packPorts([fixture.closed_tcp_port]),
    t: '500',
    c: '4',
    eh: '1500',
    gb: '0',
    fp: '0',
    ud: '1',
    up: packPorts([fixture.udp_echo_port]),
    uh: '',
    ut: '300',
    um: '4096'
  });
  assert(empty.out.ok === '1', label + ' empty udp payload failed: ' + empty.out.error_code + ':' + empty.out.error_message);
  const emptyUdp = JSON.parse(empty.out.ur);
  assert(emptyUdp.length === 1 && emptyUdp[0].sent_bytes === 0 && emptyUdp[0].sent_hex === '' && emptyUdp[0].status === 'responded' && emptyUdp[0].response_hex === '6563686f3a', label + ' empty udp payload result mismatch ' + JSON.stringify(emptyUdp));
  assert(samePorts(unpackPorts(empty.outBin.u), [fixture.udp_echo_port]), label + ' empty udp responded port mismatch');

  return full.calls[0].argsText;
}

function callRecon(runner, args) {
  const result = runner(args);
  assert(result.returned === true, 'recon plugin did not return true');
  assert(result.out.ok === '1', 'recon ' + args.a + ' failed: ' + result.out.error_code + ':' + result.out.error_message);
  assert(result.out.action === (args.a || ''), 'recon action output mismatch');
  assert(result.out.b === 'asp-powershell', 'recon backend mismatch: ' + result.out.b);
  let parsed;
  try {
    parsed = JSON.parse(result.out.result);
  } catch (err) {
    throw new Error('recon ' + args.a + ' returned invalid JSON: ' + err.message);
  }
  return parsed;
}

function runReconChecks(source, label) {
  const runner = makePluginRunner({
    source,
    label,
    dllPath: reconDll,
    expectedSource: reconCs
  });
  const invalid = runner({ a: 'bogus_action' });
  assert(invalid.returned === true, label + ' invalid action did not return true');
  assert(invalid.out.ok === '0' && invalid.out.error_code === 'invalid_action', label + ' invalid action mapping mismatch: ' + invalid.out.ok + ':' + invalid.out.error_code);

  const dnsBase = { s: fixtureHost, sp: String(fixture.dns_port), t: '2000' };
  const recordChecks = [
    ['A', fixture.dns_alpha_ipv4],
    ['AAAA', fixture.dns_aaaa],
    ['CNAME', fixture.dns_cname],
    ['NS', fixture.dns_ns],
    ['PTR', fixture.dns_ptr],
    ['MX', fixture.dns_mx_host],
    ['TXT', fixture.dns_txt],
    ['SOA', '2026122101'],
    ['SRV', '443 ' + fixture.dns_subject],
    ['CAA', fixture.dns_caa_value],
    ['ANY', fixture.dns_alpha_ipv4]
  ];
  for (const rec of recordChecks) {
    const res = callRecon(runner, Object.assign({ a: 'dns_query', n: fixture.dns_alpha_name, rt: rec[0] }, dnsBase));
    assert(res.action === 'dns_query' && res.status === 'ok' && res.rcode === 0, label + ' dns ' + rec[0] + ' status mismatch: ' + JSON.stringify(res));
    assert(Array.isArray(res.answers) && res.answers.length >= 1, label + ' dns ' + rec[0] + ' answers empty');
    assert(res.answers.some(ans => String(ans.data).indexOf(rec[1]) >= 0), label + ' dns ' + rec[0] + ' data mismatch ' + JSON.stringify(res.answers));
    if (rec[0] === 'ANY') assert(res.answers.length >= 4 && res.answers.some(ans => ans.type === 'TXT'), label + ' dns ANY mismatch');
  }
  const truncated = callRecon(runner, Object.assign({ a: 'dns_query', n: fixture.dns_truncated_name, rt: 'A' }, dnsBase));
  assert(truncated.status === 'ok' && truncated.truncated === false, label + ' dns TCP fallback status mismatch ' + JSON.stringify(truncated));
  assert(truncated.answers.some(ans => ans.data === fixture.dns_beta_ipv4), label + ' dns TCP fallback answer mismatch');
  const missing = callRecon(runner, Object.assign({ a: 'dns_query', n: fixture.dns_missing_name, rt: 'A' }, dnsBase));
  assert(missing.status === 'nxdomain' && missing.rcode === 3 && missing.answers.length === 0, label + ' dns nxdomain mismatch ' + JSON.stringify(missing));
  const fail = callRecon(runner, Object.assign({ a: 'dns_query', n: fixture.dns_fail_name, rt: 'A' }, dnsBase));
  assert(fail.status === 'servfail' && fail.rcode === 2, label + ' dns servfail mismatch ' + JSON.stringify(fail));
  const bulk = callRecon(runner, Object.assign({
    a: 'dns_bulk',
    ns: JSON.stringify([fixture.dns_alpha_name, fixture.dns_beta_name, fixture.dns_missing_name]),
    rt: 'A',
    c: '4'
  }, dnsBase));
  assert(bulk.total === 3 && bulk.resolved === 2 && bulk.failed === 1, label + ' dns bulk counts mismatch ' + JSON.stringify(bulk));
  const bulkByName = {};
  for (const item of bulk.results) bulkByName[item.name] = item;
  assert(bulkByName[fixture.dns_alpha_name].status === 'ok' && bulkByName[fixture.dns_alpha_name].answers.some(ans => ans.data === fixture.dns_alpha_ipv4), label + ' dns bulk alpha mismatch');
  assert(bulkByName[fixture.dns_beta_name].status === 'ok' && bulkByName[fixture.dns_beta_name].answers.some(ans => ans.data === fixture.dns_beta_ipv4), label + ' dns bulk beta mismatch');
  assert(bulkByName[fixture.dns_missing_name].status === 'nxdomain', label + ' dns bulk missing mismatch');
  const systemDns = callRecon(runner, { a: 'dns_query', n: 'localhost', rt: 'A', rm: 'system', t: '1000' });
  assert(systemDns.resolver_mode === 'system' && systemDns.method === 'system_resolver', label + ' dns system mode mismatch: ' + JSON.stringify(systemDns));
  assert(systemDns.server === '' && systemDns.server_port === 0 && systemDns.status === 'ok', label + ' dns system resolver metadata mismatch: ' + JSON.stringify(systemDns));
  assert(Array.isArray(systemDns.addresses) && systemDns.addresses.length > 0 && systemDns.address_count === systemDns.addresses.length, label + ' dns system addresses mismatch: ' + JSON.stringify(systemDns));
  const systemBulk = callRecon(runner, { a: 'dns_bulk', ns: JSON.stringify(['localhost']), rt: 'A', rm: 'system', c: '1', t: '1000' });
  assert(systemBulk.resolver_mode === 'system' && systemBulk.method === 'system_resolver' && systemBulk.server === '' && systemBulk.server_port === 0, label + ' dns bulk system metadata mismatch: ' + JSON.stringify(systemBulk));
  assert(systemBulk.total === 1 && systemBulk.resolved === 1 && systemBulk.results[0].address_count > 0, label + ' dns bulk system result mismatch: ' + JSON.stringify(systemBulk));

  const udpEcho = callRecon(runner, { a: 'udp_probe', h: fixtureHost, p: String(fixture.udp_echo_port), ph: '68656c6c6f', t: '800', m: '4096' });
  assert(udpEcho.status === 'responded' && udpEcho.response_hex === '6563686f3a68656c6c6f' && udpEcho.response_text === 'echo:hello', label + ' udp probe echo mismatch ' + JSON.stringify(udpEcho));
  const udpEmpty = callRecon(runner, { a: 'udp_probe', h: fixtureHost, p: String(fixture.udp_echo_port), ph: '', t: '800', m: '4096' });
  assert(udpEmpty.status === 'responded' && udpEmpty.sent_bytes === 0 && udpEmpty.response_hex === '6563686f3a', label + ' udp probe empty mismatch ' + JSON.stringify(udpEmpty));
  const udpSilent = callRecon(runner, { a: 'udp_probe', h: fixtureHost, p: String(fixture.udp_silent_port), ph: '68656c6c6f', t: '200', m: '4096' });
  assert(udpSilent.status === 'no_response' && udpSilent.error_code === 'timeout', label + ' udp probe silent mismatch ' + JSON.stringify(udpSilent));
  const udpSent = callRecon(runner, { a: 'udp_probe', h: fixtureHost, p: String(fixture.udp_echo_port), ph: '68656c6c6f', er: '0', t: '800', m: '4096' });
  assert(udpSent.status === 'sent' && udpSent.expect_response === false && udpSent.response_received === false && udpSent.response_bytes === 0, label + ' udp probe fire-and-forget mismatch ' + JSON.stringify(udpSent));

  const tcp = callRecon(runner, { a: 'tcp_probe', h: fixtureHost, p: String(fixture.http_banner_port), t: '2000', m: '4096' });
  assert(tcp.status === 'connected' && tcp.reachable === true && tcp.connected === true && tcp.read_response === true, label + ' tcp probe connection mismatch ' + JSON.stringify(tcp));
  assert(typeof tcp.response_text === 'string' && tcp.response_text.indexOf('HTTP/1.1 200 OK') >= 0, label + ' tcp probe response mismatch ' + JSON.stringify(tcp));

  const icmp = callRecon(runner, { a: 'icmp_probe', h: '127.0.0.1', t: '1000' });
  assert(icmp.action === 'icmp_probe' && icmp.host === '127.0.0.1' && typeof icmp.reachable === 'boolean', label + ' icmp probe result mismatch ' + JSON.stringify(icmp));
  assert(typeof icmp.status === 'string' && icmp.status.length > 0 && typeof icmp.method === 'string' && icmp.method.length > 0 && icmp.output_truncated === false, label + ' icmp probe metadata mismatch ' + JSON.stringify(icmp));

  const smb = callRecon(runner, { a: 'smb_probe', h: fixtureHost, p: String(fixture.smb_port), t: '2000' });
  assert(smb.status === 'ok' && smb.dialect === fixture.smb2_dialect && smb.dialect_id === 0x0302, label + ' smb2 dialect mismatch ' + JSON.stringify(smb));
  assert(smb.signing_enabled === true && smb.signing_required === false, label + ' smb2 signing mismatch ' + JSON.stringify(smb));
  assert(smb.server_guid === fixture.smb2_server_guid.toUpperCase(), label + ' smb2 guid mismatch ' + JSON.stringify(smb));
  assert(smb.security_blob_hex === Buffer.from(fixture.smb2_security).toString('hex'), label + ' smb2 security mismatch ' + JSON.stringify(smb));
  const smb1 = callRecon(runner, { a: 'smb_probe', h: fixtureHost, p: String(fixture.smb1_port), t: '2000' });
  assert(smb1.status === 'ok' && smb1.smb_version === 'SMB1' && smb1.dialect === 'NT LM 0.12', label + ' smb1 fallback mismatch ' + JSON.stringify(smb1));
  const nb = callRecon(runner, { a: 'netbios_probe', h: fixtureHost, p: String(fixture.netbios_port), t: '1500' });
  assert(nb.status === 'ok' && nb.netbios_name === fixture.netbios_name && nb.workgroup === fixture.netbios_workgroup && nb.mac_address === fixture.netbios_mac, label + ' netbios identity mismatch ' + JSON.stringify(nb));
  assert(nb.name_count === 2 && nb.names.some(n => n.name === fixture.netbios_workgroup && n.group === true && n.flags === 0x8400), label + ' netbios names mismatch ' + JSON.stringify(nb.names));
  const oxid = callRecon(runner, { a: 'oxid_probe', h: fixtureHost, p: String(fixture.oxid_port), t: '2000' });
  assert(oxid.status === 'ok' && oxid.binding_ack_result === 0 && oxid.server_alive === true && oxid.endpoint === fixture.oxid_endpoint, label + ' oxid mismatch ' + JSON.stringify(oxid));
  const ms17v = callRecon(runner, { a: 'ms17_probe', h: fixtureHost, p: String(fixture.ms17_vuln_port), t: '4000' });
  assert(ms17v.status === 'vulnerable' && ms17v.vulnerable === true && ms17v.access_denied === false && ms17v.smb1_negotiated === true && ms17v.session_setup === true && ms17v.tree_connect === true && ms17v.pipe_probe_sent === true, label + ' ms17 vulnerable mismatch ' + JSON.stringify(ms17v));
  const ms17p = callRecon(runner, { a: 'ms17_probe', h: fixtureHost, p: String(fixture.ms17_patched_port), t: '4000' });
  assert(ms17p.status === 'patched' && ms17p.vulnerable === false && ms17p.access_denied === true, label + ' ms17 patched mismatch ' + JSON.stringify(ms17p));
  return runner;
}

function parseBridgeLines(output) {
  const map = {};
  for (const line of String(output).split('\n')) {
    const clean = line.replace(/\r/g, '');
    const eq = clean.indexOf('=');
    if (eq > 0) map[clean.substring(0, eq)] = clean.substring(eq + 1);
  }
  return map;
}

let capturedPortScanArgs = '';
for (const [label, source] of portScanScripts) {
  const argsText = runPortScanChecks(source, label, false);
  if (!capturedPortScanArgs) capturedPortScanArgs = argsText;
}
const xmlRunner = makePluginRunner({
  source: portScanScripts[0][1],
  label: 'port_scan_xmlhttp',
  dllPath: portScanDll,
  expectedSource: portScanCs,
  openPorts: [fixture.http_banner_port, fixture.ssh_banner_port, fixture.mysql_banner_port, fixture.redis_banner_port],
  xmlMode: true
});
const xmlFp = xmlRunner({
  ip: fixtureHost,
  p: packPorts([fixture.http_banner_port, fixture.ssh_banner_port, fixture.mysql_banner_port, fixture.redis_banner_port]),
  t: '500',
  c: '8',
  eh: '3000',
  gb: '0',
  fp: '1',
  ud: '0',
  bt: '500',
  bb: '2048',
  up: packPorts([]),
  uh: '',
  ut: '300',
  um: '4096'
});
assert(xmlFp.out.ok === '1', 'port_scan_xmlhttp failed: ' + xmlFp.out.error_code + ':' + xmlFp.out.error_message);
assert(xmlFp.out.b === 'xmlhttp', 'port_scan_xmlhttp backend mismatch: ' + xmlFp.out.b);
assert(JSON.parse(xmlFp.out.fp).length === 4, 'port_scan_xmlhttp fingerprint count mismatch');
assert(JSON.parse(xmlFp.out.bn).length === 0 && JSON.parse(xmlFp.out.ur).length === 0, 'port_scan_xmlhttp unexpected banner/udp output');
assert(xmlFp.outBin.u && xmlFp.outBin.u.length === 0, 'port_scan_xmlhttp unexpected responded UDP ports');

const reconRunner = runReconChecks(reconScripts[0][1], 'recon');
const recon58Runner = makePluginRunner({
  source: reconScripts[1][1],
  label: 'recon_js58',
  dllPath: reconDll,
  expectedSource: reconCs
});
const recon58Dns = callRecon(recon58Runner, { a: 'dns_query', n: fixture.dns_alpha_name, rt: 'A', s: fixtureHost, sp: String(fixture.dns_port), t: '2000' });
assert(recon58Dns.status === 'ok' && recon58Dns.answers.some(ans => ans.data === fixture.dns_alpha_ipv4), 'recon_js58 DNS mismatch');
const recon58Nb = callRecon(recon58Runner, { a: 'netbios_probe', h: fixtureHost, p: String(fixture.netbios_port), t: '1500' });
assert(recon58Nb.status === 'ok' && recon58Nb.netbios_name === fixture.netbios_name, 'recon_js58 NetBIOS mismatch');

const reconEnhance = spawnSync(dotnetBin, [cliDll, reconDll, '_port_scan_enhance', '-'], {
  input: capturedPortScanArgs,
  encoding: 'utf8',
  maxBuffer: 32 * 1024 * 1024,
  timeout: 60000
});
assert(!reconEnhance.error && reconEnhance.status === 0, 'recon bridge port-scan enhance spawn failed: ' + String(reconEnhance.stderr || ''));
const reconEnhanceMap = parseBridgeLines(reconEnhance.stdout);
assert(reconEnhanceMap.ok === '1', 'recon bridge port-scan enhance failed: ' + reconEnhance.stdout);
assert(JSON.parse(reconEnhanceMap.bn).length === 4 && JSON.parse(reconEnhanceMap.fp).length === 4 && JSON.parse(reconEnhanceMap.ur).length === 2, 'recon bridge port-scan enhance output mismatch');
assert(reconEnhanceMap.u === Buffer.from([(fixture.udp_echo_port >> 8) & 255, fixture.udp_echo_port & 255]).toString('hex'), 'recon bridge port-scan enhance responded UDP mismatch: ' + reconEnhanceMap.u);
const reconEnhanceUdpOff = spawnSync(dotnetBin, [cliDll, reconDll, '_port_scan_enhance', '-'], {
  input: JSON.stringify({
    h: fixtureHost,
    op: String(fixture.http_banner_port),
    gb: '1',
    fp: '0',
    ud: '0',
    bt: '500',
    bb: '2048',
    up: String(fixture.udp_echo_port),
    uh: 'zz',
    ut: '300',
    um: '4096',
    eh: '1500'
  }),
  encoding: 'utf8',
  maxBuffer: 32 * 1024 * 1024,
  timeout: 60000
});
assert(!reconEnhanceUdpOff.error && reconEnhanceUdpOff.status === 0, 'recon bridge udp-disabled spawn failed: ' + String(reconEnhanceUdpOff.stderr || ''));
const reconEnhanceUdpOffMap = parseBridgeLines(reconEnhanceUdpOff.stdout);
assert(reconEnhanceUdpOffMap.ok === '1', 'recon bridge udp-disabled scan failed: ' + reconEnhanceUdpOff.stdout);
assert(JSON.parse(reconEnhanceUdpOffMap.bn).length === 1 && JSON.parse(reconEnhanceUdpOffMap.fp).length === 0 && JSON.parse(reconEnhanceUdpOffMap.ur).length === 0 && reconEnhanceUdpOffMap.u === '', 'recon bridge udp-disabled output mismatch: ' + reconEnhanceUdpOff.stdout);

console.log('Verified Classic ASP JScript bridge args, real C# bridges, fixture port_scan enhanced protocols and 9 net.recon actions (' + (portScanScripts.length + 1) + ' port_scan variants, ' + reconScripts.length + ' recon variants)');
