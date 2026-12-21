'use strict';

/**
 * NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for Node.js 16+.
 * Zero external dependencies; uses built-in net module with event-driven concurrent probing.
 */
const net = require('net');
const dgram = require('dgram');
const dns = require('dns');

const DEF_TIMEOUT_MS = 800;
const MAX_TIMEOUT_MS = 5000;
const DEF_CONCURRENCY = 64;
const MAX_CONCURRENCY = 128;
const DEF_DEADLINE_MS = 15000;
const MAX_DEADLINE_MS = 25000;
const MAX_PORTS = 1024;

function argStr(args, key, def) {
  const v = args && args[key];
  if (v === undefined || v === null) return def;
  return Buffer.isBuffer(v) ? (v.length ? v.toString('utf8') : def) : String(v);
}

function argInt(args, key, def) {
  const v = args && args[key];
  if (typeof v === 'number' && Number.isFinite(v)) return v | 0;
  if (typeof v === 'bigint') return Number(v);
  const s = argStr(args, key, '').trim();
  if (!s) return def;
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function parsePorts(args) {
  const raw = args && args.p;
  if (Buffer.isBuffer(raw) && raw.length >= 2 && (raw.length & 1) === 0) {
    const out = [];
    for (let i = 0; i < raw.length; i += 2) {
      const p = raw.readUInt16BE(i);
      if (p >= 1 && p <= 65535) out.push(p);
    }
    return out;
  }
  const csv = argStr(args, 'ports', '').trim();
  if (!csv) return [];
  const out = [];
  for (const tok of csv.split(/[\s,]+/)) {
    const p = parseInt(tok, 10);
    if (Number.isFinite(p) && p >= 1 && p <= 65535) out.push(p);
  }
  return out;
}

function probePort(ip, port, timeoutMs) {
  return new Promise((resolve) => {
    let settled = false;
    const sock = new net.Socket();
    const finish = (isOpen) => {
      if (settled) return;
      settled = true;
      sock.removeAllListeners();
      sock.destroy();
      resolve(isOpen);
    };
    sock.setTimeout(timeoutMs);
    sock.once('connect', () => finish(true));
    sock.once('timeout', () => finish(false));
    sock.once('error', () => finish(false));
    try {
      sock.connect(port, ip);
    } catch (_) {
      finish(false);
    }
  });
}


const UDP_SERVICES = {
  53: 'domain', 67: 'dhcp', 68: 'dhcp', 69: 'tftp', 111: 'rpcbind', 123: 'ntp', 137: 'netbios-ns',
  161: 'snmp', 162: 'snmptrap', 500: 'isakmp', 514: 'syslog', 1900: 'ssdp', 5353: 'mdns', 5355: 'llmnr',
  11211: 'memcache', 27017: 'mongodb',
};

const PORT_SERVICES = {
  21: 'ftp', 22: 'ssh', 23: 'telnet', 25: 'smtp', 53: 'domain', 80: 'http', 110: 'pop3', 111: 'rpcbind',
  135: 'msrpc', 137: 'netbios-ns', 139: 'netbios-ssn', 143: 'imap', 161: 'snmp', 389: 'ldap', 443: 'https',
  445: 'smb', 465: 'smtps', 514: 'syslog', 587: 'smtp', 631: 'ipp', 636: 'ldaps', 873: 'rsync', 993: 'imaps',
  995: 'pop3s', 1080: 'socks', 1433: 'mssql', 1521: 'oracle', 2049: 'nfs', 2375: 'docker', 3000: 'http-alt',
  3306: 'mysql', 3389: 'rdp', 5000: 'http-alt', 5432: 'postgresql', 5900: 'vnc', 5985: 'winrm', 6379: 'redis',
  6443: 'kubernetes', 7001: 'weblogic', 8000: 'http-alt', 8008: 'http-alt', 8080: 'http-proxy', 8081: 'http-alt',
  8088: 'http-alt', 8443: 'https-alt', 8888: 'http-alt', 9000: 'http-alt', 9090: 'http-alt', 9200: 'elasticsearch',
  11211: 'memcache', 27017: 'mongodb', 50000: 'http-alt',
};
const HTTP_PORTS = new Set([80, 443, 8000, 8008, 8080, 8081, 8088, 8888, 9000, 9090, 3000, 5000, 7001, 9200, 8088, 8009, 8080]);
const SERVICE_PORTS = new Set([80, 8000, 8008, 8080, 8081, 8088, 8888, 9000, 9090, 3000, 5000, 7001, 9200, 5985, 50000]);

function argBytes(args, key) {
  const raw = args && args[key];
  if (Buffer.isBuffer(raw)) return raw;
  if (raw instanceof Uint8Array) return Buffer.from(raw);
  if (typeof raw === 'string' && raw.length) return Buffer.from(raw, 'latin1');
  return Buffer.alloc(0);
}

function unpackPorts(buf) {
  const out = [];
  if (!buf || buf.length < 2) return out;
  for (let i = 0; i + 1 < buf.length; i += 2) {
    const p = buf.readUInt16BE(i);
    if (p >= 1 && p <= 65535) out.push(p);
  }
  return out;
}

function hexOf(buf) { return Buffer.from(buf || []).toString('hex'); }

function decodeStrictHexPayload(raw) {
  const cleaned = String(raw || '').replace(/[\t\n\v\f\r ]/g, '');
  if (!cleaned) return { ok: true, payload: Buffer.alloc(0) };
  if (cleaned.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(cleaned)) return { ok: false, payload: Buffer.alloc(0) };
  return { ok: true, payload: Buffer.from(cleaned, 'hex') };
}

function probeForPort(port) {
  if (HTTP_PORTS.has(port)) return Buffer.from('HEAD / HTTP/1.0\r\nHost: localhost\r\nUser-Agent: NetRecon/1.0\r\nConnection: close\r\n\r\n', 'ascii');
  if (port === 6379) return Buffer.from('*1\r\n$4\r\nPING\r\n', 'ascii');
  if (port === 11211) return Buffer.from('version\r\n', 'ascii');
  if (port === 3306) return null;
  return null;
}

function captureBanner(ip, port, timeoutMs, maxBytes) {
  return new Promise((resolve) => {
    const started = Date.now();
    const out = { port, banner: '', raw_hex: '', bytes_read: 0, duration_ms: 0 };
    let settled = false;
    const chunks = [];
    let total = 0;
    const sock = new net.Socket();
    const finish = (code, message) => {
      if (settled) return;
      settled = true;
      try { sock.removeAllListeners(); sock.destroy(); } catch (_) {}
      const buf = Buffer.concat(chunks).slice(0, maxBytes);
      out.bytes_read = buf.length;
      out.raw_hex = buf.length ? buf.toString('hex') : '';
      out.banner = buf.length ? buf.toString('utf8') : '';
      if (code) out.error_code = code;
      if (message) out.error_message = message;
      out.duration_ms = Date.now() - started;
      if (!out.raw_hex) delete out.raw_hex;
      resolve(out);
    };
    const timer = setTimeout(() => {
      if (total > 0) finish();
      else finish('banner_timeout', 'no banner received before timeout');
    }, Math.max(20, timeoutMs));
    sock.setTimeout(Math.max(20, timeoutMs));
    sock.once('connect', () => {
      const probe = probeForPort(port);
      if (probe) { try { sock.write(probe); } catch (_) {} }
    });
    sock.on('data', (d) => {
      chunks.push(Buffer.from(d));
      total += d.length;
      if (total >= maxBytes) { clearTimeout(timer); finish(); }
    });
    sock.once('end', () => { clearTimeout(timer); if (total > 0) finish(); else finish('banner_empty', 'connection closed without banner bytes'); });
    sock.once('close', () => { clearTimeout(timer); if (settled) return; if (total > 0) finish(); else finish('banner_empty', 'connection closed without banner bytes'); });
    sock.once('timeout', () => { clearTimeout(timer); if (total > 0) finish(); else finish('banner_timeout', 'no banner received before timeout'); });
    sock.once('error', (err) => {
      clearTimeout(timer);
      if (total > 0) finish();
      else finish('banner_connect_failed', err && err.message ? err.message : String(err));
    });
    try { sock.connect(port, ip); } catch (err) {
      clearTimeout(timer);
      finish('banner_connect_failed', err && err.message ? err.message : String(err));
    }
  });
}

function extractBannerFingerprint(port, rawBanner, rawBuffer) {
  const banner = rawBanner || '';
  const raw = rawBuffer || Buffer.alloc(0);
  const lower = banner.toLowerCase();
  const firstLine = banner.split(/\r?\n/)[0] || '';
  const evidence = [];
  if (banner.startsWith('SSH-')) {
    const m = banner.match(/SSH-\d+(?:\.\d+)?-([^\r\n]+)/);
    let product = '';
    let version = '';
    if (m) {
      const sw = m[1].trim();
      const om = sw.match(/^OpenSSH[_-]([^\s]+)/i);
      if (om) { product = 'OpenSSH'; version = om[1]; }
      else {
        const pm = sw.match(/^([A-Za-z0-9._-]+)[_-]([0-9][A-Za-z0-9._-]*)/);
        if (pm) { product = pm[1]; version = pm[2]; }
        else product = sw.split(/[\s_-]/)[0] || 'SSH';
      }
    }
    return { port, service: 'ssh', product, version, confidence: 'high', evidence: [`banner: ${firstLine}`] };
  }
  const httpMatch = lower.includes('http/') || /^HTTP\/\d/i.test(banner) || /server:/i.test(banner);
  if (httpMatch) {
    let product = '';
    let version = '';
    const sm = banner.match(/Server:\s*([^\r\n]+)/i);
    if (sm) {
      const sv = sm[1].trim();
      const vm = sv.match(/^([A-Za-z][A-Za-z0-9._-]*)\/\s*([0-9][0-9A-Za-z._-]*)/);
      if (vm) { product = vm[1]; version = vm[2]; }
      else product = sv.split(/\s+/)[0] || sv;
    }
    const tm = banner.match(/<title>\s*([^<]+?)\s*<\/title>/i);
    const service = (/https/i.test(lower) || port === 443 || port === 8443 || port === 8443) ? 'https' : (port === 8080 ? 'http-proxy' : 'http');
    return { port, service, product, version, confidence: 'high', evidence: [`banner: ${firstLine}`, tm ? `title: ${tm[1]}` : 'HTTP response header observed'].filter(Boolean) };
  }
  if (/^220[\s-]/.test(banner)) {
    if (/ftp/i.test(lower) || /vsftpd|proftpd|filezilla|pure-ftpd/i.test(lower)) {
      let product = ''; let version = '';
      const vm = banner.match(/(vsFTPd|ProFTPD|FileZilla Server|Pure-FTPd)[\s\/_-]*([0-9][0-9A-Za-z._-]*)?/i);
      if (vm) { product = vm[1]; version = vm[2] || ''; }
      return { port, service: 'ftp', product, version, confidence: 'high', evidence: [`banner: ${firstLine}`] };
    }
    if (/smtp|esmtp|postfix|exim|sendmail/i.test(lower)) {
      let product = ''; let version = '';
      for (const p of ['Postfix', 'Exim', 'Sendmail', 'Microsoft ESMTP', 'Exchange']) {
        const re = new RegExp(p.replace(/\s+/g, '\\s+') + '[^\\r\\n]*?([0-9]+\\.[0-9][0-9A-Za-z._-]*)?', 'i');
        const m = banner.match(re);
        if (m) { product = p; version = m[1] || ''; break; }
      }
      return { port, service: 'smtp', product, version, confidence: 'high', evidence: [`banner: ${firstLine}`] };
    }
  }
  if (banner.startsWith('+OK') && !/^\+OK(?:\s|$)/i.test(banner) === false) {
    let product = ''; let version = '';
    const vm = banner.match(/(Dovecot|Courier|Cyrus)[^\d]*([0-9][0-9A-Za-z._-]*)?/i);
    if (vm) { product = vm[1]; version = vm[2] || ''; }
    return { port, service: 'pop3', product, version, confidence: /^\+OK/i.test(firstLine) ? 'medium' : 'low', evidence: [`banner: ${firstLine}`] };
  }
  if (banner.startsWith('* OK')) {
    let product = ''; let version = '';
    const vm = banner.match(/(Dovecot|Courier|Cyrus|Exchange)[^\d]*([0-9][0-9A-Za-z._-]*)?/i);
    if (vm) { product = vm[1]; version = vm[2] || ''; }
    return { port, service: 'imap', product, version, confidence: 'medium', evidence: [`banner: ${firstLine}`] };
  }
  if (/redis_version:/.test(lower) || /^-ERR|^\+PONG|^# Server/.test(firstLine)) {
    let version = '';
    const vm = banner.match(/redis_version:([0-9][0-9A-Za-z._-]*)/i);
    if (vm) version = vm[1];
    return { port, service: 'redis', product: 'Redis', version, confidence: 'high', evidence: [`banner: ${firstLine}`] };
  }
  if (/^(?:STAT\s+)?version\s+/i.test(firstLine)) {
    const vm = firstLine.match(/^(?:STAT\s+)?version\s+([^\s]+)/i);
    return { port, service: 'memcached', product: 'Memcached', version: vm ? vm[1] : '', confidence: 'high', evidence: [`banner: ${firstLine}`] };
  }
  if (/RFB \d+\.\d+/.test(banner)) {
    const vm = banner.match(/RFB (\d+\.\d+)/);
    return { port, service: 'vnc', product: 'RFB', version: vm ? vm[1] : '', confidence: 'high', evidence: [`banner: ${firstLine}`] };
  }
  if (raw.length >= 5 && raw[4] === 0x0a) {
    let end = 5;
    while (end < raw.length && raw[end] !== 0 && end < 128) end++;
    const version = end > 5 ? raw.subarray(5, end).toString('latin1') : '';
    return { port, service: 'mysql', product: 'MySQL', version, confidence: 'high', evidence: ['mysql_handshake_version=' + version] };
  }
  if (banner.length >= 3 && banner.charCodeAt(0) === 0x16 && banner.charCodeAt(1) === 0x03) {
    const svc = (port === 443 || port === 8443 || port === 465 || port === 993 || port === 995 || port === 636) ? 'https' : 'tls';
    return { port, service: svc, product: '', version: '', confidence: 'medium', evidence: ['banner: TLS handshake record'] };
  }
  if ((banner.length >= 4 && banner.slice(0, 4) === '\xfeSMB') || (banner.length >= 4 && banner.slice(0, 4) === '\xffSMB')) {
    return { port, service: 'smb', product: 'SMB', version: banner.slice(0, 4) === '\xfeSMB' ? '2/3' : '1', confidence: 'high', evidence: ['banner: SMB protocol header'] };
  }
  if (banner.length >= 4 && banner.charCodeAt(0) === 0x03 && banner.charCodeAt(1) === 0x00 && (port === 3389 || banner.includes('\x00\x00\x00'))) {
    if (port === 3389) return { port, service: 'rdp', product: 'RDP', version: '', confidence: 'medium', evidence: ['banner: TPKT record on RDP port'] };
  }
  if (/^\xff[\xfb-\xfe]/.test(banner) || /login:/i.test(lower) || port === 23) {
    return { port, service: 'telnet', product: '', version: '', confidence: (port === 23 || /login:/i.test(lower)) ? 'medium' : 'low', evidence: [`banner: ${firstLine.slice(0, 80)}`] };
  }
  if (/EHLO|HELO/i.test(banner) && /smtp/i.test(lower)) {
    return { port, service: 'smtp', product: '', version: '', confidence: 'medium', evidence: [`banner: ${firstLine}`] };
  }
  return null;
}

function fingerprintPort(port, bannerItem) {
  const banner = bannerItem && bannerItem.banner ? bannerItem.banner : '';
  const raw = bannerItem && typeof bannerItem.raw_hex === 'string' ? Buffer.from(bannerItem.raw_hex, 'hex') : Buffer.alloc(0);
  const parsed = extractBannerFingerprint(port, banner, raw);
  if (parsed) return parsed;
  const mapped = PORT_SERVICES[port];
  if (mapped) {
    const product = mapped === 'http' ? '' : '';
    return { port, service: mapped, product, version: '', confidence: 'low', evidence: [`well-known port mapping: ${port}=${mapped}`] };
  }
  return null;
}

function udpProbe(host, port, payload, timeoutMs, maxBytes) {
  return new Promise((resolve) => {
    const started = Date.now();
    const out = {
      host, port, status: 'error', sent_hex: payload.toString('hex'), sent_bytes: payload.length,
      response_hex: '', response_base64: '', response_text: '', response_bytes: 0,
      service: UDP_SERVICES[port] || '', duration_ms: 0,
    };
    dns.lookup(host, { family: 0 }, (lerr, address, family) => {
      if (lerr) {
        out.status = 'error'; out.error_code = 'resolve_failed'; out.error_message = lerr.message || String(lerr);
        out.duration_ms = Date.now() - started;
        return resolve(out);
      }
      const sock = dgram.createSocket(family === 6 ? 'udp6' : 'udp4');
      let done = false;
      const finish = (result) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        try { sock.removeAllListeners(); sock.close(); } catch (_) {}
        Object.assign(out, result);
        out.duration_ms = Date.now() - started;
        resolve(out);
      };
      const timer = setTimeout(() => finish({ status: 'no_response', error_code: 'timeout', error_message: 'no UDP response received before timeout' }), Math.max(20, timeoutMs));
      sock.once('message', (msg, rinfo) => {
        const data = Buffer.from(msg).slice(0, maxBytes);
        finish({
          status: 'responded', response_hex: data.toString('hex'), response_base64: data.toString('base64'),
          response_text: data.toString('utf8'), response_bytes: data.length,
          source: `${rinfo.address}:${rinfo.port}`,
        });
      });
      sock.once('error', (err) => {
        const code = err && err.code === 'ECONNREFUSED' ? 'port_unreachable' : 'udp_error';
        finish({ status: 'error', error_code: code, error_message: err && err.message ? err.message : String(err) });
      });
      try { sock.send(payload, port, address, (err) => { if (err) finish({ status: 'error', error_code: 'udp_error', error_message: err.message || String(err) }); }); }
      catch (err) { finish({ status: 'error', error_code: 'udp_error', error_message: err.message || String(err) }); }
    });
  });
}

module.exports = {
  async exec(args) {
    const t0 = Date.now();
    const ip = argStr(args, 'ip', '').trim();
    if (!ip) return { ok: '0', error_code: 'invalid_ip', error_message: 'ip is required' };
    const ports = parsePorts(args);
    if (!ports.length) return { ok: '0', error_code: 'invalid_ports', error_message: 'ports list is required' };
    if (ports.length > MAX_PORTS) return { ok: '0', error_code: 'invalid_ports', error_message: 'too many ports' };

    const timeoutMs = Math.max(100, Math.min(MAX_TIMEOUT_MS, argInt(args, 't', DEF_TIMEOUT_MS)));
    const conc = Math.max(1, Math.min(MAX_CONCURRENCY, Math.min(ports.length, argInt(args, 'c', DEF_CONCURRENCY))));
    const deadlineMs = Math.max(500, Math.min(MAX_DEADLINE_MS, argInt(args, 'd', DEF_DEADLINE_MS)));
    const hardDeadline = t0 + deadlineMs;

    const open = [];
    let idx = 0;
    let checked = 0;

    async function worker() {
      while (idx < ports.length) {
        const rem = hardDeadline - Date.now();
        if (rem <= 0) break;
        const port = ports[idx++];
        const isOpen = await probePort(ip, port, Math.min(timeoutMs, Math.max(50, rem)));
        checked++;
        if (isOpen) open.push(port);
      }
    }

    await Promise.all(Array.from({ length: conc }, () => worker()));

    const packed = Buffer.allocUnsafe(open.length * 2);
    for (let i = 0; i < open.length; i++) packed.writeUInt16BE(open[i], i * 2);

    const grabBanners = argStr(args, 'gb', '') === '1';
    const wantFingerprint = argStr(args, 'fp', '') === '1';
    const udpEnabled = argStr(args, 'ud', '') === '1';
    const enhanced = grabBanners || wantFingerprint || udpEnabled;
    if (!enhanced) {
      return {
        ok: '1',
        o: packed,
        n: String(checked),
        ms: String(Date.now() - t0),
        b: 'net',
      };
    }
    const bannerTimeoutMs = Math.max(100, Math.min(5000, argInt(args, 'bt', 1200)));
    const bannerMaxBytes = Math.max(64, Math.min(8192, argInt(args, 'bb', 2048)));
    const udpTimeoutMs = Math.max(100, Math.min(10000, argInt(args, 'ut', 1500)));
    const udpMaxBytes = Math.max(64, Math.min(65536, argInt(args, 'um', 4096)));
    const budgetMs = Math.max(300, Math.min(15000, argInt(args, 'eh', 6000)));
    const enhancedDeadline = Date.now() + budgetMs;
    const sortedOpen = Array.from(new Set(open)).sort((a, b) => a - b);
    const banners = [];
    const fingerprints = [];
    const bannerByPort = new Map();
    if (grabBanners || wantFingerprint) {
      for (const port of sortedOpen) {
        const rem = enhancedDeadline - Date.now();
        if (rem < 20) break;
        const item = await captureBanner(ip, port, Math.min(bannerTimeoutMs, Math.max(20, rem)), bannerMaxBytes);
        if (grabBanners) banners.push(item);
        bannerByPort.set(port, item);
      }
    }
    if (wantFingerprint) {
      for (const port of sortedOpen) {
        if (enhancedDeadline - Date.now() < 10 && fingerprints.length > 0) break;
        const fp = fingerprintPort(port, bannerByPort.get(port));
        if (fp) fingerprints.push(fp);
      }
    }
    const udpResults = [];
    const respondedUdp = [];
    if (udpEnabled) {
      const upRaw = argBytes(args, 'up');
      const udpPorts = Array.from(new Set(unpackPorts(upRaw))).sort((a, b) => a - b);
      const decodedPayload = decodeStrictHexPayload(argStr(args, 'uh', ''));
      if (!decodedPayload.ok) return { ok: '0', error_code: 'invalid_udp_payload', error_message: 'udp payload hex is invalid' };
      const payload = decodedPayload.payload;
      for (const port of udpPorts) {
        const rem = enhancedDeadline - Date.now();
        if (rem < 20) {
          udpResults.push({
            host: ip, port, status: 'error', sent_hex: payload.toString('hex'), sent_bytes: payload.length,
            response_bytes: 0, service: UDP_SERVICES[port] || '', error_code: 'budget_exhausted',
            error_message: 'enhanced phase budget exhausted', duration_ms: 0,
          });
          continue;
        }
        const out = await udpProbe(ip, port, payload, Math.min(udpTimeoutMs, Math.max(20, rem)), udpMaxBytes);
        udpResults.push(out);
        if (out.status === 'responded') respondedUdp.push(port);
      }
      respondedUdp.sort((a, b) => a - b);
    }
    const uPacked = Buffer.allocUnsafe(respondedUdp.length * 2);
    for (let i = 0; i < respondedUdp.length; i++) uPacked.writeUInt16BE(respondedUdp[i], i * 2);
    const result = {
      ok: '1',
      o: packed,
      n: String(checked),
      ms: String(Date.now() - t0),
      b: 'net',
    };
    if (grabBanners) result.bn = JSON.stringify(banners);
    if (wantFingerprint) result.fp = JSON.stringify(fingerprints);
    if (udpEnabled) {
      result.ur = JSON.stringify(udpResults);
      result.u = uPacked;
    }
    return result;
  },
  close() {},
};
