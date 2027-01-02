'use strict';

const net = require('net');
const dgram = require('dgram');
const dns = require('dns');
const crypto = require('crypto');
const childProcess = require('child_process');

const PLUGIN_ID = 'net.recon';
const PLUGIN_VERSION = '1.0.0';
const QTYPES = { A: 1, NS: 2, CNAME: 5, SOA: 6, PTR: 12, MX: 15, TXT: 16, AAAA: 28, SRV: 33, ANY: 255, CAA: 257 };
const QTYPE_NAMES = { 1: 'A', 2: 'NS', 5: 'CNAME', 6: 'SOA', 12: 'PTR', 15: 'MX', 16: 'TXT', 28: 'AAAA', 33: 'SRV', 255: 'ANY', 257: 'CAA' };
const RCODE_NAMES = { 0: 'NOERROR', 1: 'FORMERR', 2: 'SERVFAIL', 3: 'NXDOMAIN', 4: 'NOTIMP', 5: 'REFUSED' };
const UDP_SERVICES = {
  53: 'domain', 67: 'dhcp', 68: 'dhcp', 69: 'tftp', 111: 'rpcbind', 123: 'ntp', 137: 'netbios-ns', 138: 'netbios-dgm',
  161: 'snmp', 162: 'snmptrap', 500: 'isakmp', 514: 'syslog', 520: 'rip', 1900: 'ssdp', 4500: 'ipsec-nat-t',
  5353: 'mdns', 5355: 'llmnr', 11211: 'memcache', 27017: 'mongodb',
};

function argStr(args, key, def) {
  const v = args && args[key];
  if (v === undefined || v === null) return def;
  if (Buffer.isBuffer(v)) return v.length ? v.toString('utf8') : def;
  const s = String(v);
  return s.length ? s : def;
}

function argInt(args, key, def) {
  const v = args && args[key];
  if (typeof v === 'number' && Number.isFinite(v)) return v | 0;
  const s = argStr(args, key, '').trim();
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function argBool(args, key, def) {
  const v = args && args[key];
  if (typeof v === 'boolean') return v;
  const s = argStr(args, key, '').trim().toLowerCase();
  if (!s) return def;
  if (s === '1' || s === 'true' || s === 'yes' || s === 'on') return true;
  if (s === '0' || s === 'false' || s === 'no' || s === 'off') return false;
  return def;
}

function sleep(ms) { return new Promise((resolve) => setTimeout(resolve, ms)); }

function normalizeName(name) {
  let s = String(name || '').trim();
  if (s.endsWith('.')) s = s.slice(0, -1);
  return s;
}

function hex(buf) { return Buffer.from(buf || []).toString('hex'); }

function decodeStrictHexPayload(raw) {
  const cleaned = String(raw || '').replace(/[\t\n\v\f\r ]/g, '');
  if (!cleaned) return { ok: true, payload: Buffer.alloc(0) };
  if (cleaned.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(cleaned)) return { ok: false, payload: Buffer.alloc(0) };
  return { ok: true, payload: Buffer.from(cleaned, 'hex') };
}

function isValidUtf8Buffer(buf) {
  const s = Buffer.from(buf).toString('utf8');
  return Buffer.from(s, 'utf8').equals(Buffer.from(buf));
}

function textOf(buf) {
  if (!buf || !buf.length) return '';
  return Buffer.from(buf).toString('utf8');
}

function ipv6String(buf) {
  const groups = [];
  for (let i = 0; i < 16; i += 2) groups.push(buf.readUInt16BE(i));
  let bestStart = -1;
  let bestLen = 0;
  for (let i = 0; i < 8;) {
    if (groups[i] !== 0) { i++; continue; }
    let j = i;
    while (j < 8 && groups[j] === 0) j++;
    if (j - i > bestLen && j - i >= 2) { bestStart = i; bestLen = j - i; }
    i = j;
  }
  const parts = [];
  for (let i = 0; i < 8;) {
    if (i === bestStart) {
      parts.push('');
      if (bestStart === 0) parts.push('');
      i += bestLen;
      if (i === 8) parts.push('');
      continue;
    }
    parts.push(groups[i].toString(16));
    i++;
  }
  let out = parts.join(':');
  if (out.startsWith(':::')) out = '::' + out.slice(3);
  if (out === '::' && bestLen === 0) out = '0:0:0:0:0:0:0:0';
  return out;
}

function formatGuid(buf) {
  const b = Buffer.from(buf);
  const p = (n, w) => b.slice(n, n + w).toString('hex').toUpperCase();
  const d1 = p(0, 4).match(/../g).reverse().join('');
  const d2 = p(4, 2).match(/../g).reverse().join('');
  const d3 = p(6, 2).match(/../g).reverse().join('');
  const d4 = p(8, 2);
  const d5 = p(10, 6);
  return `${d1}-${d2}-${d3}-${d4}-${d5}`;
}

function filetimeToIso(buf) {
  const value = buf.readBigUInt64LE(0);
  const unixMs = Number(value / 10000n - 11644473600000n);
  if (!Number.isFinite(unixMs) || unixMs < 0) return '';
  const date = new Date(unixMs);
  if (Number.isNaN(date.getTime())) return '';
  return date.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

function serverDefault() {
  try {
    const servers = dns.getServers();
    if (servers && servers.length) {
      let s = servers[0];
      if (s.startsWith('[') && s.includes(']')) s = s.slice(1, s.indexOf(']'));
      const idx = s.lastIndexOf(':');
      if (idx > 0 && s.indexOf(':') === idx) s = s.slice(0, idx);
      const pct = s.indexOf('%');
      if (pct > 0) s = s.slice(0, pct);
      if (s) return s;
    }
  } catch (_) {}
  return '8.8.8.8';
}

class Conn {
  constructor(sock) {
    this.sock = sock;
    this.buf = Buffer.alloc(0);
    this.waiters = [];
    this.readers = [];
    this.closed = false;
    this.err = null;
    sock.on('data', (d) => { this.buf = Buffer.concat([this.buf, d]); this.pump(); });
    sock.on('close', () => { this.closed = true; this.pump(); });
    sock.on('error', (e) => { this.err = e; this.closed = true; this.pump(); });
  }
  pump() {
    while (this.waiters.length) {
      const w = this.waiters[0];
      if (this.buf.length >= w.n) {
        this.waiters.shift();
        clearTimeout(w.timer);
        const out = this.buf.slice(0, w.n);
        this.buf = this.buf.slice(w.n);
        w.resolve(out);
      } else if (this.closed) {
        this.waiters.shift();
        clearTimeout(w.timer);
        w.reject(this.err || Object.assign(new Error('connection closed'), { code: 'ECONNRESET' }));
      } else {
        break;
      }
    }
    for (let i = 0; i < this.readers.length;) {
      const r = this.readers[i];
      if (this.buf.length >= r.max) {
        this.readers.splice(i, 1);
        clearTimeout(r.timer);
        r.settle({ data: this.buf.slice(0, r.max), truncated: true, reason: 'max' });
      } else if (this.closed) {
        this.readers.splice(i, 1);
        clearTimeout(r.timer);
        r.settle({ data: this.buf.slice(0, r.max), truncated: false, reason: this.err ? 'error' : 'closed', err: this.err });
      } else {
        i++;
      }
    }
  }
  readExact(n, timeoutMs) {
    return new Promise((resolve, reject) => {
      if (n === 0) return resolve(Buffer.alloc(0));
      const w = { n, resolve, reject, timer: null };
      w.timer = setTimeout(() => {
        const idx = this.waiters.indexOf(w);
        if (idx >= 0) this.waiters.splice(idx, 1);
        reject(Object.assign(new Error('read timeout'), { code: 'ETIMEDOUT' }));
      }, Math.max(1, timeoutMs));
      this.waiters.push(w);
      this.pump();
    });
  }
  readUpTo(maxBytes, timeoutMs) {
    return new Promise((resolve) => {
      const r = { max: maxBytes, timer: null, settle: null };
      r.settle = (value) => {
        const idx = this.readers.indexOf(r);
        if (idx >= 0) this.readers.splice(idx, 1);
        clearTimeout(r.timer);
        resolve(value);
      };
      r.timer = setTimeout(() => {
        r.settle({ data: this.buf.slice(0, r.max), truncated: false, reason: 'timeout', err: null });
      }, Math.max(1, timeoutMs));
      this.readers.push(r);
      this.pump();
    });
  }
  close() { try { this.sock.destroy(); } catch (_) {} }
}

function connectTCP(host, port, timeoutMs) {
  return new Promise((resolve, reject) => {
    const sock = new net.Socket();
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      sock.destroy();
      reject(Object.assign(new Error('connect timeout'), { code: 'ETIMEDOUT' }));
    }, Math.max(1, timeoutMs));
    sock.once('connect', () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve({ sock, conn: new Conn(sock) });
    });
    sock.once('error', (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      sock.destroy();
      reject(err);
    });
    sock.setTimeout(0);
    try { sock.connect(port, host); } catch (err) {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      reject(err);
    }
  });
}

function transportStatus(err) {
  const code = err && err.code ? String(err.code) : '';
  if (code === 'ECONNREFUSED') return 'refused';
  if (code === 'ETIMEDOUT' || code === 'ESOCKETTIMEDOUT') return 'timeout';
  return 'error';
}

async function readNetbiosFrame(conn, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (true) {
    const rem = deadline - Date.now();
    if (rem <= 0) throw Object.assign(new Error('read timeout'), { code: 'ETIMEDOUT' });
    const hdr = await conn.readExact(4, rem);
    const type = hdr[0];
    const len = (hdr[1] << 16) | (hdr[2] << 8) | hdr[3];
    if (len > 16 * 1024 * 1024) throw Object.assign(new Error('invalid SMB frame length'), { code: 'EPROTO' });
    const body = await conn.readExact(len, Math.max(1, deadline - Date.now()));
    if (type === 0x85) continue;
    if (type !== 0x00) throw Object.assign(new Error(`unexpected NetBIOS session type 0x${type.toString(16)}`), { code: 'EPROTO' });
    return Buffer.concat([hdr, body]);
  }
}

function netbiosFrame(payload) {
  const hdr = Buffer.alloc(4);
  hdr[0] = 0;
  hdr.writeUIntBE(payload.length, 1, 3);
  return Buffer.concat([hdr, payload]);
}

async function tcpRequestFrame(host, port, requestFrame, timeoutMs) {
  const { sock, conn } = await connectTCP(host, port, timeoutMs);
  try {
    sock.write(requestFrame);
    const resp = await readNetbiosFrame(conn, timeoutMs);
    return resp;
  } finally {
    conn.close();
  }
}

function dnsEncodeName(name) {
  const parts = normalizeName(name).split('.').filter((p) => p.length > 0);
  const chunks = [];
  for (const part of parts) {
    const b = Buffer.from(part, 'utf8');
    chunks.push(Buffer.from([b.length]), b);
  }
  chunks.push(Buffer.from([0]));
  return Buffer.concat(chunks);
}

function buildDNSQuery(id, name, qtype) {
  const header = Buffer.alloc(12);
  header.writeUInt16BE(id, 0);
  header.writeUInt16BE(0x0100, 2);
  header.writeUInt16BE(1, 4);
  const question = Buffer.concat([dnsEncodeName(name), Buffer.from([qtype >> 8, qtype & 0xff, 0, 1])]);
  return Buffer.concat([header, question]);
}

function readDNSName(buf, offset) {
  const labels = [];
  let pos = offset;
  let next = -1;
  let jumps = 0;
  while (pos < buf.length) {
    const len = buf[pos];
    if (len === 0) {
      pos++;
      if (next < 0) next = pos;
      break;
    }
    if ((len & 0xc0) === 0xc0) {
      if (pos + 1 >= buf.length) throw new Error('truncated DNS compression pointer');
      if (next < 0) next = pos + 2;
      pos = ((len & 0x3f) << 8) | buf[pos + 1];
      jumps++;
      if (jumps > 128) throw new Error('DNS compression pointer loop');
      continue;
    }
    if (len > 63 || pos + 1 + len > buf.length) throw new Error('invalid DNS label');
    labels.push(buf.slice(pos + 1, pos + 1 + len).toString('latin1'));
    pos += 1 + len;
  }
  if (next < 0) next = pos;
  return { name: labels.length ? labels.join('.') : '.', next };
}

function parseDNSResponse(buf, id) {
  if (!buf || buf.length < 12) throw new Error('DNS response shorter than 12 bytes');
  const respId = buf.readUInt16BE(0);
  const flags = buf.readUInt16BE(2);
  const qd = buf.readUInt16BE(4);
  const an = buf.readUInt16BE(6);
  const ns = buf.readUInt16BE(8);
  const ar = buf.readUInt16BE(10);
  if (respId !== id) throw new Error('DNS transaction id mismatch');
  const rcode = flags & 0x0f;
  const truncated = (flags & 0x0200) !== 0;
  const out = { rcode, truncated, answers: [], authorities: [], additionals: [] };
  let off = 12;
  for (let i = 0; i < qd; i++) {
    const qn = readDNSName(buf, off);
    off = qn.next + 4;
    if (off > buf.length) throw new Error('truncated DNS question');
  }
  const total = an + ns + ar;
  for (let i = 0; i < total; i++) {
    const rn = readDNSName(buf, off);
    off = rn.next;
    if (off + 10 > buf.length) throw new Error('truncated DNS record header');
    const type = buf.readUInt16BE(off);
    const rclass = buf.readUInt16BE(off + 2);
    const ttl = buf.readUInt32BE(off + 4);
    const rdlen = buf.readUInt16BE(off + 8);
    off += 10;
    if (off + rdlen > buf.length) throw new Error('truncated DNS rdata');
    const rdata = buf.slice(off, off + rdlen);
    let data = '';
    let rawHex = '';
    try {
      switch (type) {
        case 1:
          if (rdlen === 4) data = Array.from(rdata).join('.');
          else rawHex = hex(rdata);
          break;
        case 28:
          if (rdlen === 16) data = ipv6String(rdata);
          else rawHex = hex(rdata);
          break;
        case 2:
        case 5:
        case 12:
          data = readDNSName(buf, off).name;
          break;
        case 15:
          if (rdlen >= 3) data = `${rdata.readUInt16BE(0)} ${readDNSName(buf, off + 2).name}`;
          break;
        case 16: {
          const chunks = [];
          let p = 0;
          while (p < rdata.length) {
            const l = rdata[p++];
            if (p + l > rdata.length) break;
            chunks.push(rdata.slice(p, p + l).toString('utf8'));
            p += l;
          }
          data = chunks.join('');
          break;
        }
        case 6: {
          const mname = readDNSName(buf, off);
          const rname = readDNSName(buf, mname.next);
          let p = rname.next;
          if (p + 20 <= buf.length) {
            const nums = [];
            for (let k = 0; k < 5; k++) { nums.push(buf.readUInt32BE(p)); p += 4; }
            data = `${mname.name} ${rname.name} ${nums.join(' ')}`;
          }
          break;
        }
        case 33:
          if (rdlen >= 7) {
            const priority = rdata.readUInt16BE(0);
            const weight = rdata.readUInt16BE(2);
            const port = rdata.readUInt16BE(4);
            const target = readDNSName(buf, off + 6).name;
            data = `${priority} ${weight} ${port} ${target}`;
          }
          break;
        case 257:
          if (rdlen >= 2) {
            const flagsByte = rdata[0];
            const tagLen = rdata[1];
            if (2 + tagLen <= rdlen) {
              const tag = rdata.slice(2, 2 + tagLen).toString('ascii');
              const value = rdata.slice(2 + tagLen).toString('utf8');
              data = `${flagsByte} ${tag} "${value}"`;
            }
          }
          break;
        default:
          break;
      }
    } catch (_) {
      data = '';
    }
    if (!data && !rawHex) rawHex = hex(rdata);
    const rec = {
      name: rn.name,
      type: QTYPE_NAMES[type] || `TYPE${type}`,
      class: `IN`,
      ttl,
      data,
    };
    if (rawHex) rec.raw_hex = rawHex;
    if (i < an) out.answers.push(rec);
    else if (i < an + ns) out.authorities.push(rec);
    else out.additionals.push(rec);
    off += rdlen;
  }
  return out;
}

async function dnsUDPSend(server, port, query, timeoutMs) {
  const lookup = await new Promise((resolve, reject) => {
    dns.lookup(server, { family: 0 }, (err, address, family) => {
      if (err) reject(err); else resolve({ address, family });
    });
  });
  const socket = dgram.createSocket(lookup.family === 6 ? 'udp6' : 'udp4');
  try {
    return await new Promise((resolve, reject) => {
      let done = false;
      const finish = (fn, val) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        socket.removeAllListeners();
        try { socket.close(); } catch (_) {}
        fn(val);
      };
      const timer = setTimeout(() => finish(resolve, { timeout: true }), timeoutMs);
      socket.once('message', (msg, rinfo) => finish(resolve, { data: Buffer.from(msg), source: rinfo }));
      socket.once('error', (err) => finish(reject, err));
      socket.send(query, port, lookup.address, (err) => { if (err) finish(reject, err); });
    });
  } catch (err) {
    try { socket.close(); } catch (_) {}
    throw err;
  }
}

async function dnsTCPExchange(server, port, query, timeoutMs) {
  const { sock, conn } = await connectTCP(server, port, timeoutMs);
  try {
    const len = Buffer.alloc(2);
    len.writeUInt16BE(query.length, 0);
    sock.write(Buffer.concat([len, query]));
    const hdr = await conn.readExact(2, timeoutMs);
    const n = hdr.readUInt16BE(0);
    return await conn.readExact(n, timeoutMs);
  } finally {
    conn.close();
  }
}

async function dnsSystemCore(name, recordType, timeoutMs) {
  const t0 = Date.now();
  const rt = (recordType || 'A').toUpperCase();
  const queryName = normalizeName(name);
  const result = {
    action: 'dns_query', query: queryName, record_type: rt, resolver_mode: 'system', method: 'system_resolver',
    server: '', server_port: 0, status: 'error', rcode: 0, rcode_name: '', answers: [], addresses: [], address_count: 0,
    authorities: [], additionals: [], truncated: false, duration_ms: 0,
  };
  const outcome = await new Promise((resolve) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      resolve({ timeout: true });
    }, Math.max(1, timeoutMs));
    try {
      dns.lookup(queryName, { all: true }, (err, addresses) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (err) resolve({ err });
        else resolve({ addresses: Array.isArray(addresses) ? addresses : [] });
      });
    } catch (err) {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve({ err });
    }
  });
  if (outcome.timeout) {
    result.error_code = 'resolve_failed';
    result.error_message = `system resolver timed out after ${timeoutMs} ms`;
    result.duration_ms = Date.now() - t0;
    return result;
  }
  if (outcome.err) {
    result.error_code = 'resolve_failed';
    result.error_message = outcome.err && outcome.err.message ? outcome.err.message : String(outcome.err);
    result.duration_ms = Date.now() - t0;
    return result;
  }
  const seen = new Set();
  const addresses = [];
  for (const entry of outcome.addresses) {
    if (!entry || !entry.address || addresses.length >= 64) continue;
    const address = String(entry.address);
    if (seen.has(address)) continue;
    seen.add(address);
    addresses.push(address);
  }
  result.addresses = addresses;
  result.address_count = addresses.length;
  if (!addresses.length) {
    result.error_code = 'resolve_failed';
    result.error_message = `resolver returned no addresses for ${queryName}`;
    result.duration_ms = Date.now() - t0;
    return result;
  }
  result.status = 'ok';
  result.rcode = 0;
  result.rcode_name = 'NOERROR';
  result.answers = addresses.map((address) => ({
    name: queryName, type: address.indexOf(':') >= 0 ? 'AAAA' : 'A', class: 'IN', ttl: 0, data: address,
  }));
  result.duration_ms = Date.now() - t0;
  return result;
}

async function dnsQueryCore(name, recordType, serverRaw, port, timeoutMs, resolverMode) {
  const mode = resolverMode === 'system' ? 'system' : 'dns';
  if (mode === 'system') return dnsSystemCore(name, recordType, timeoutMs);
  const t0 = Date.now();
  const server = serverRaw || serverDefault();
  const rt = (recordType || 'A').toUpperCase();
  const qtype = QTYPES[rt] || 1;
  const queryName = normalizeName(name);
  const result = {
    action: 'dns_query', query: queryName, record_type: rt, resolver_mode: 'dns', method: 'dns_udp',
    server, server_port: port, status: 'error', rcode: 0, rcode_name: '', answers: [], authorities: [],
    additionals: [], truncated: false, duration_ms: 0,
  };
  const id = crypto.randomBytes(2).readUInt16BE(0);
  const query = buildDNSQuery(id, queryName, qtype);
  let respBuf = null;
  try {
    const udp = await dnsUDPSend(server, port, query, timeoutMs);
    if (udp.timeout) {
      result.status = 'timeout';
      result.error_code = 'dns_timeout';
      result.error_message = 'DNS query timed out';
    } else {
      respBuf = udp.data;
      const truncated = respBuf.length >= 4 && (respBuf.readUInt16BE(2) & 0x0200) !== 0;
      if (truncated) {
        const remaining = Math.max(100, timeoutMs - (Date.now() - t0));
        const tcpResp = await dnsTCPExchange(server, port, query, remaining);
        respBuf = tcpResp;
      }
    }
  } catch (err) {
    const code = err && err.code ? String(err.code) : '';
    if (code === 'ETIMEDOUT' || code === 'ESOCKETTIMEDOUT') {
      result.status = 'timeout';
      result.error_code = 'dns_timeout';
      result.error_message = 'DNS query timed out';
    } else {
      result.status = 'error';
      result.error_code = 'dns_error';
      result.error_message = err && err.message ? err.message : String(err);
    }
  }
  if (respBuf) {
    result.raw_response_hex = hex(respBuf);
    try {
      const parsed = parseDNSResponse(respBuf, id);
      result.rcode = parsed.rcode;
      result.rcode_name = RCODE_NAMES[parsed.rcode] || `RCODE${parsed.rcode}`;
      result.answers = parsed.answers;
      result.authorities = parsed.authorities;
      result.additionals = parsed.additionals;
      result.truncated = parsed.truncated;
      if (parsed.rcode === 0) result.status = 'ok';
      else if (parsed.rcode === 3) result.status = 'nxdomain';
      else if (parsed.rcode === 2) result.status = 'servfail';
      else if (parsed.rcode === 5) result.status = 'refused';
      else result.status = 'error';
    } catch (parseErr) {
      result.status = 'error';
      result.error_code = 'dns_error';
      result.error_message = parseErr.message;
    }
  }
  result.duration_ms = Date.now() - t0;
  return result;
}

async function handleDNSQuery(args) {
  const name = argStr(args, 'n', '').trim();
  const rt = argStr(args, 'rt', 'A').trim().toUpperCase();
  const mode = argStr(args, 'rm', 'dns').trim().toLowerCase();
  const server = argStr(args, 's', '').trim();
  const spRaw = argStr(args, 'sp', '').trim();
  const port = mode === 'system' ? (spRaw === '' ? 0 : argInt(args, 'sp', -1)) : (spRaw === '' ? 53 : argInt(args, 'sp', 53));
  const timeoutMs = Math.max(100, argInt(args, 't', 3000));
  if (!name) return { ok: false, error_code: 'invalid_name', error_message: 'DNS name is required' };
  if (mode !== 'dns' && mode !== 'system') return { ok: false, error_code: 'invalid_resolver_mode', error_message: 'resolver_mode must be dns or system' };
  if (mode === 'system' && (server !== '' || port !== 0)) return { ok: false, error_code: 'invalid_resolver_mode', error_message: 'server and server_port cannot be set when resolver_mode is system' };
  const result = await dnsQueryCore(name, rt, mode === 'system' ? '' : server, mode === 'system' ? 0 : port, timeoutMs, mode);
  return { ok: true, result };
}

async function handleDNSBulk(args) {
  const t0 = Date.now();
  let names = [];
  try {
    const raw = argStr(args, 'ns', '[]');
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) names = parsed.map((x) => String(x));
  } catch (err) {
    return { ok: false, error_code: 'invalid_names', error_message: 'names must be a JSON array', result: null };
  }
  const rt = argStr(args, 'rt', 'A').trim().toUpperCase();
  const mode = argStr(args, 'rm', 'dns').trim().toLowerCase();
  if (mode !== 'dns' && mode !== 'system') return { ok: false, error_code: 'invalid_resolver_mode', error_message: 'resolver_mode must be dns or system' };
  const serverRaw = argStr(args, 's', '').trim();
  const spRaw = argStr(args, 'sp', '').trim();
  const systemPort = spRaw === '' ? 0 : argInt(args, 'sp', -1);
  if (mode === 'system' && (serverRaw !== '' || systemPort !== 0)) return { ok: false, error_code: 'invalid_resolver_mode', error_message: 'server and server_port cannot be set when resolver_mode is system' };
  const server = mode === 'system' ? '' : (serverRaw || serverDefault());
  const port = mode === 'system' ? 0 : (spRaw === '' ? 53 : argInt(args, 'sp', 53));
  const timeoutMs = Math.max(100, argInt(args, 't', 3000));
  const concurrency = Math.max(1, Math.min(32, argInt(args, 'c', 8)));
  const results = new Array(names.length);
  let next = 0;
  async function worker() {
    while (true) {
      const idx = next++;
      if (idx >= names.length) break;
      const q = await dnsQueryCore(names[idx], rt, server, port, timeoutMs, mode);
      results[idx] = {
        name: names[idx],
        status: q.status,
        rcode: q.rcode,
        rcode_name: q.rcode_name,
        answers: q.answers,
        duration_ms: q.duration_ms,
      };
      if (mode === 'system') {
        results[idx].addresses = q.addresses || [];
        results[idx].address_count = q.address_count || 0;
      }
      if (q.error_code) results[idx].error_code = q.error_code;
      if (q.error_message) results[idx].error_message = q.error_message;
    }
  }
  await Promise.all(Array.from({ length: Math.min(concurrency, Math.max(1, names.length)) }, () => worker()));
  let resolved = 0;
  for (const item of results) if (item && item.status === 'ok') resolved++;
  const total = names.length;
  return {
    ok: true,
    result: {
      action: 'dns_bulk', record_type: rt, resolver_mode: mode, method: mode === 'system' ? 'system_resolver' : 'dns_udp',
      server, server_port: port,
      total, resolved, failed: total - resolved, duration_ms: Date.now() - t0, results,
    },
  };
}

async function udpExchangeCore(host, port, payload, timeoutMs, maxBytes, expectResponse) {
  const t0 = Date.now();
  const sent = Buffer.from(payload || []);
  const out = {
    host, port, status: 'error', expect_response: expectResponse !== false, response_received: false,
    sent_hex: hex(sent), sent_bytes: sent.length,
    response_hex: '', response_base64: '', response_text: '', response_bytes: 0,
    service: UDP_SERVICES[port] || '', duration_ms: 0,
  };
  let lookup;
  try {
    lookup = await new Promise((resolve, reject) => {
      dns.lookup(host, { family: 0 }, (err, address, family) => err ? reject(err) : resolve({ address, family }));
    });
  } catch (err) {
    out.status = 'error';
    out.error_code = 'resolve_failed';
    out.error_message = err && err.message ? err.message : String(err);
    out.duration_ms = Date.now() - t0;
    return out;
  }
  const socket = dgram.createSocket(lookup.family === 6 ? 'udp6' : 'udp4');
  try {
    if (out.expect_response === false) {
      await new Promise((resolve, reject) => {
        socket.send(sent, port, lookup.address, (err) => err ? reject(err) : resolve());
      });
      out.status = 'sent';
      out.duration_ms = Date.now() - t0;
      return out;
    }
    const res = await new Promise((resolve, reject) => {
      let done = false;
      const finish = (fn, val) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        socket.removeAllListeners();
        try { socket.close(); } catch (_) {}
        fn(val);
      };
      const timer = setTimeout(() => finish(resolve, { timeout: true }), timeoutMs);
      socket.once('message', (msg, rinfo) => finish(resolve, { data: Buffer.from(msg).slice(0, maxBytes), rinfo }));
      socket.once('error', (err) => finish(reject, err));
      socket.send(sent, port, lookup.address, (err) => { if (err) finish(reject, err); });
    });
    if (res.timeout) {
      out.status = 'no_response';
      out.error_code = 'timeout';
      out.error_message = 'no UDP response received before timeout';
    } else {
      const data = res.data;
      out.status = 'responded';
      out.response_received = true;
      out.response_hex = hex(data);
      out.response_base64 = data.toString('base64');
      out.response_text = textOf(data);
      out.response_bytes = data.length;
      if (res.rinfo) out.source = `${res.rinfo.address}:${res.rinfo.port}`;
    }
  } catch (err) {
    const code = err && err.code ? String(err.code) : '';
    out.status = 'error';
    out.error_code = (code === 'ECONNREFUSED' || code === 'ECONNRESET') ? 'port_unreachable' : 'udp_error';
    out.error_message = err && err.message ? err.message : String(err);
  } finally {
    try { socket.close(); } catch (_) {}
  }
  out.duration_ms = Date.now() - t0;
  return out;
}

async function handleUDPProbe(args) {
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 0);
  const payloadHex = argStr(args, 'ph', '');
  const expectResponse = argBool(args, 'er', true);
  const timeoutMs = Math.max(50, argInt(args, 't', 1500));
  const maxBytes = Math.max(64, Math.min(65536, argInt(args, 'm', 4096)));
  if (!host) return { ok: false, error_code: 'invalid_host', error_message: 'host is required' };
  if (port < 1 || port > 65535) return { ok: false, error_code: 'invalid_port', error_message: 'port is required' };
  const decodedPayload = decodeStrictHexPayload(payloadHex);
  if (!decodedPayload.ok) return { ok: false, error_code: 'invalid_payload', error_message: 'payload hex is invalid' };
  const payload = decodedPayload.payload;
  const result = await udpExchangeCore(host, port, payload, timeoutMs, maxBytes, expectResponse);
  result.action = 'udp_probe';
  return { ok: true, result };
}

function smb2NegotiateRequest() {
  const header = Buffer.alloc(64);
  header.write('\xfeSMB', 0, 'binary');
  header.writeUInt16LE(64, 4);
  header.writeUInt16LE(0, 6);
  header.writeUInt32LE(0, 8);
  header.writeUInt16LE(0, 12);
  header.writeUInt16LE(1, 14);
  header.writeUInt32LE(0, 16);
  header.writeUInt32LE(0, 20);
  header.writeBigUInt64LE(0n, 24);
  header.writeUInt32LE(0, 32);
  header.writeUInt32LE(0, 36);
  header.writeBigUInt64LE(0n, 40);
  const dialects = [0x0202, 0x0210, 0x0300, 0x0302];
  const body = Buffer.alloc(36 + dialects.length * 2);
  body.writeUInt16LE(36, 0);
  body.writeUInt16LE(dialects.length, 2);
  body.writeUInt16LE(1, 4);
  crypto.randomBytes(16).copy(body, 8);
  dialects.forEach((d, i) => body.writeUInt16LE(d, 36 + i * 2));
  return netbiosFrame(Buffer.concat([header, body]));
}

function smb1NegotiateRequest(mid) {
  const dialects = ['NT LM 0.12', 'LANMAN2.1'];
  const parts = [];
  for (const d of dialects) {
    parts.push(Buffer.from([2]), Buffer.from(d, 'ascii'), Buffer.from([0]));
  }
  const bytes = Buffer.concat(parts);
  const header = Buffer.alloc(32);
  header.write('\xffSMB', 0, 'binary');
  header[4] = 0x72;
  header[9] = 0x18;
  header.writeUInt16LE(0xc853, 10);
  header.writeUInt16LE(mid, 30);
  const params = Buffer.from([0]);
  const bc = Buffer.alloc(2);
  bc.writeUInt16LE(bytes.length, 0);
  return netbiosFrame(Buffer.concat([header, params, bc, bytes]));
}

function parseSMB2HeaderStatus(payload) {
  if (payload.length < 64) return null;
  if (payload.slice(0, 4).toString('binary') !== '\xfeSMB') return null;
  return payload.readUInt32LE(8);
}

function dialectName(id) {
  const map = {
    0x0202: 'SMB 2.0.2', 0x0210: 'SMB 2.1', 0x0300: 'SMB 3.0', 0x0302: 'SMB 3.0.2', 0x0311: 'SMB 3.1.1',
    0x02ff: 'SMB 2.???',
  };
  return map[id] || `0x${id.toString(16).padStart(4, '0')}`;
}

function parseSMB2Negotiate(payload) {
  const status = payload.readUInt32LE(8);
  const out = {
    status, dialectId: 0, dialect: '', capabilities: 0, maxTransact: 0, maxRead: 0, maxWrite: 0,
    serverGuid: '', serverTime: '', securityBlob: Buffer.alloc(0), signingEnabled: false, signingRequired: false,
  };
  if (payload.length < 64 + 64) return out;
  const body = payload.slice(64);
  if (body.readUInt16LE(0) !== 65) return out;
  const secMode = body.readUInt16LE(2);
  out.signingEnabled = (secMode & 1) !== 0;
  out.signingRequired = (secMode & 2) !== 0;
  out.dialectId = body.readUInt16LE(4);
  out.dialect = dialectName(out.dialectId);
  out.serverGuid = formatGuid(body.slice(8, 24));
  out.capabilities = body.readUInt32LE(24);
  out.maxTransact = body.readUInt32LE(28);
  out.maxRead = body.readUInt32LE(32);
  out.maxWrite = body.readUInt32LE(36);
  out.serverTime = filetimeToIso(body.slice(40, 48));
  const secOff = body.readUInt16LE(56);
  const secLen = body.readUInt16LE(58);
  if (secOff >= 64 && secLen > 0 && secOff + secLen <= payload.length) {
    out.securityBlob = payload.slice(secOff, secOff + secLen);
  }
  return out;
}

function parseSMB1Negotiate(payload) {
  if (payload.length < 33 || payload.slice(0, 4).toString('binary') !== '\xffSMB') return null;
  const command = payload[4];
  const status = payload.readUInt32LE(5);
  if (command !== 0x72) return null;
  const out = { status, dialectIndex: -1, securityMode: 0, capabilities: 0, challengeLen: 0, serverTime: '' };
  if (payload.length >= 33 && payload[32] === 17 && payload.length >= 33 + 34) {
    let p = 33;
    out.dialectIndex = payload.readUInt16LE(p);
    out.securityMode = payload.readUInt16LE(p + 2);
    out.maxBufferSize = payload.readUInt32LE(p + 6);
    out.capabilities = payload.readUInt32LE(p + 18);
    const ft = Buffer.alloc(8);
    payload.copy(ft, 0, p + 22, p + 30);
    out.serverTime = filetimeToIso(ft);
    out.challengeLen = payload[p + 32];
  }
  return out;
}

function smbBaseResult(action, host, port) {
  return {
    action, host, port, status: 'error',
    signing_enabled: false, signing_required: false, evidence: [], duration_ms: 0,
  };
}

async function handleSMBProbe(args) {
  const t0 = Date.now();
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 445);
  const timeoutMs = Math.max(100, Math.min(15000, argInt(args, 't', 3000)));
  const result = smbBaseResult('smb_probe', host, port);
  const req2 = smb2NegotiateRequest();
  result.request_hex = hex(req2);
  let resp2 = null;
  let lastErr = null;
  try {
    resp2 = await tcpRequestFrame(host, port, req2, timeoutMs);
  } catch (err) {
    lastErr = err;
  }
  if (resp2) {
    result.response_hex = hex(resp2);
    const payload = resp2.slice(4);
    if (parseSMB2HeaderStatus(payload) !== null) {
      const parsed = parseSMB2Negotiate(payload);
      result.smb_status = parsed.status;
      result.smb_status_hex = `0x${parsed.status.toString(16).padStart(8, '0')}`;
      result.dialect_id = parsed.dialectId;
      result.dialect = parsed.dialect;
      result.smb_version = parsed.dialectId >= 0x0300 ? 'SMB3' : 'SMB2';
      result.signing_enabled = parsed.signingEnabled;
      result.signing_required = parsed.signingRequired;
      result.server_guid = parsed.serverGuid;
      result.capabilities = parsed.capabilities;
      result.max_transact_size = parsed.maxTransact;
      result.max_read_size = parsed.maxRead;
      result.max_write_size = parsed.maxWrite;
      result.server_time = parsed.serverTime;
      result.security_blob_hex = hex(parsed.securityBlob);
      result.status = parsed.status === 0 ? 'ok' : 'no_smb';
      result.evidence.push(`SMB2 NEGOTIATE status=${result.smb_status_hex}`);
      if (parsed.dialect) result.evidence.push(`dialect=${parsed.dialect}`);
      result.evidence.push(`signing_enabled=${parsed.signingEnabled}`);
      result.evidence.push(`signing_required=${parsed.signingRequired}`);
      if (parsed.securityBlob.length) result.evidence.push(`security_blob_bytes=${parsed.securityBlob.length}`);
      if (result.status === 'ok') { result.duration_ms = Date.now() - t0; return { ok: true, result }; }
    }
  }
  if (!lastErr) {
    try {
      const req1 = smb1NegotiateRequest(1);
      const resp1 = await tcpRequestFrame(host, port, req1, timeoutMs);
      const payload = resp1.slice(4);
      const parsed1 = parseSMB1Negotiate(payload);
      if (parsed1) {
        result.request_hex = hex(req1);
        result.response_hex = hex(resp1);
        result.status = parsed1.status === 0 ? 'ok' : 'no_smb';
        result.smb_version = 'SMB1';
        result.dialect = 'NT LM 0.12';
        result.dialect_id = 0x0101;
        result.smb_status = parsed1.status;
        result.smb_status_hex = `0x${parsed1.status.toString(16).padStart(8, '0')}`;
        result.signing_enabled = (parsed1.securityMode & 1) !== 0;
        result.signing_required = (parsed1.securityMode & 2) !== 0;
        result.capabilities = parsed1.capabilities;
        result.server_time = parsed1.serverTime;
        result.evidence.push(`SMB1 NEGOTIATE status=${result.smb_status_hex}`);
        result.evidence.push(`dialect_index=${parsed1.dialectIndex}`);
        result.duration_ms = Date.now() - t0;
        return { ok: true, result };
      }
      result.status = 'no_smb';
      result.evidence.push('service responded but did not return an SMB negotiate response');
    } catch (err1) {
      lastErr = err1;
    }
  }
  if (lastErr) {
    const status = transportStatus(lastErr);
    result.status = status === 'refused' ? 'refused' : (status === 'timeout' ? 'timeout' : 'error');
    result.error_code = status === 'refused' ? 'connection_refused' : (status === 'timeout' ? 'timeout' : 'socket_error');
    result.error_message = lastErr && lastErr.message ? lastErr.message : String(lastErr);
  }
  result.duration_ms = Date.now() - t0;
  return { ok: true, result };
}

function encodeNetbiosName(name16) {
  const out = Buffer.alloc(32);
  for (let i = 0; i < 16; i++) {
    const b = i < name16.length ? name16[i] : 0;
    out[i * 2] = 0x41 + ((b >> 4) & 0x0f);
    out[i * 2 + 1] = 0x41 + (b & 0x0f);
  }
  return out;
}

function buildNbstatQuery() {
  const name16 = Buffer.alloc(16, 0);
  name16[0] = 0x2a;
  const tid = crypto.randomBytes(2).readUInt16BE(0);
  const header = Buffer.alloc(12);
  header.writeUInt16BE(tid, 0);
  header.writeUInt16BE(0, 2);
  header.writeUInt16BE(1, 4);
  const question = Buffer.concat([Buffer.from([32]), encodeNetbiosName(name16), Buffer.from([0]), Buffer.from([0, 0x21, 0, 1])]);
  return { tid, packet: Buffer.concat([header, question]) };
}

function parseNbstatResponse(buf, expectedTid) {
  if (!buf || buf.length < 12) throw new Error('NetBIOS response too short');
  const tid = buf.readUInt16BE(0);
  const flags = buf.readUInt16BE(2);
  const qd = buf.readUInt16BE(4);
  const an = buf.readUInt16BE(6);
  if ((flags & 0x8000) === 0) throw new Error('NetBIOS packet is not a response');
  if (expectedTid !== undefined && tid !== expectedTid) throw new Error('NetBIOS transaction id mismatch');
  if (an < 1) throw new Error('NetBIOS response contains no answers');
  let off = 12;
  for (let i = 0; i < qd; i++) {
    const qn = readDNSName(buf, off);
    off = qn.next + 4;
  }
  const out = { tid, flags, names: [], mac: '', stats: [] };
  for (let i = 0; i < an; i++) {
    const anName = readDNSName(buf, off);
    off = anName.next;
    if (off + 10 > buf.length) throw new Error('truncated NetBIOS answer');
    const type = buf.readUInt16BE(off);
    const cls = buf.readUInt16BE(off + 2);
    const ttl = buf.readUInt32BE(off + 4);
    const rdlen = buf.readUInt16BE(off + 8);
    off += 10;
    if (off + rdlen > buf.length) throw new Error('truncated NetBIOS rdata');
    if (type === 0x21 && cls === 1 && rdlen >= 1) {
      let p = off;
      const count = buf[p++];
      for (let n = 0; n < count; n++) {
        if (p + 18 > off + rdlen) break;
        let rawName = buf.slice(p, p + 15).toString('latin1').replace(/\0+$/g, '').replace(/ +$/g, '');
        const suffix = buf[p + 15];
        const nflags = buf.readUInt16BE(p + 16);
        out.names.push({ name: rawName, suffix, flags: nflags, group: (nflags & 0x8000) !== 0 });
        p += 18;
      }
      if (p + 6 <= off + rdlen) {
        const mac = buf.slice(p, p + 6);
        out.mac = Array.from(mac).map((x) => x.toString(16).padStart(2, '0')).join(':');
        p += 6;
        while (p + 4 <= off + rdlen) { out.stats.push(buf.readUInt32BE(p)); p += 4; }
      }
    }
    off += rdlen;
  }
  return out;
}

async function handleNetBIOSProbe(args) {
  const t0 = Date.now();
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 137);
  const timeoutMs = Math.max(100, Math.min(15000, argInt(args, 't', 2500)));
  const result = {
    action: 'netbios_probe', host, port, status: 'error', name_count: 0,
    names: [], evidence: [], duration_ms: 0,
  };
  const q = buildNbstatQuery();
  result.request_hex = hex(q.packet);
  let lookup;
  try {
    lookup = await new Promise((resolve, reject) => {
      dns.lookup(host, { family: 0 }, (err, address, family) => err ? reject(err) : resolve({ address, family }));
    });
  } catch (err) {
    result.status = 'error';
    result.error_code = 'resolve_failed';
    result.error_message = err && err.message ? err.message : String(err);
    result.duration_ms = Date.now() - t0;
    return { ok: true, result };
  }
  const socket = dgram.createSocket(lookup.family === 6 ? 'udp6' : 'udp4');
  try {
    const res = await new Promise((resolve, reject) => {
      let done = false;
      const finish = (fn, val) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        socket.removeAllListeners();
        try { socket.close(); } catch (_) {}
        fn(val);
      };
      const timer = setTimeout(() => finish(resolve, { timeout: true }), timeoutMs);
      socket.once('message', (msg, rinfo) => finish(resolve, { data: Buffer.from(msg), rinfo }));
      socket.once('error', (err) => finish(reject, err));
      socket.send(q.packet, port, lookup.address, (err) => { if (err) finish(reject, err); });
    });
    if (res.timeout) {
      result.status = 'timeout';
      result.error_code = 'timeout';
      result.error_message = 'NetBIOS node status query timed out';
    } else {
      result.response_hex = hex(res.data);
      const parsed = parseNbstatResponse(res.data, q.tid);
      result.transaction_id = parsed.tid;
      result.flags = parsed.flags;
      result.names = parsed.names;
      result.name_count = parsed.names.length;
      result.mac_address = parsed.mac;
      result.statistics = parsed.stats;
      if (res.rinfo) result.source_ip = res.rinfo.address;
      const primary = parsed.names.find((n) => !n.group && n.suffix === 0x00) || parsed.names.find((n) => !n.group);
      const group = parsed.names.find((n) => n.group && n.suffix === 0x00) || parsed.names.find((n) => n.group);
      if (primary) result.netbios_name = primary.name;
      if (group) result.workgroup = group.name;
      result.status = 'ok';
      result.evidence.push(`nbstat_names=${parsed.names.length}`);
      if (result.netbios_name) result.evidence.push(`netbios_name=${result.netbios_name}`);
      if (result.workgroup) result.evidence.push(`workgroup=${result.workgroup}`);
      if (result.mac_address) result.evidence.push(`mac_address=${result.mac_address}`);
    }
  } catch (err) {
    const code = err && err.code ? String(err.code) : '';
    result.status = 'error';
    result.error_code = (code === 'ECONNREFUSED' || code === 'ECONNRESET') ? 'port_unreachable' : 'netbios_error';
    result.error_message = err && err.message ? err.message : String(err);
  } finally {
    try { socket.close(); } catch (_) {}
  }
  result.duration_ms = Date.now() - t0;
  return { ok: true, result };
}

function uuidBytes(str) {
  const hexStr = str.replace(/-/g, '');
  const raw = Buffer.from(hexStr, 'hex');
  const out = Buffer.alloc(16);
  raw.copy(out, 0, 0, 4);
  out[0] = raw[3]; out[1] = raw[2]; out[2] = raw[1]; out[3] = raw[0];
  out[4] = raw[5]; out[5] = raw[4];
  out[6] = raw[7]; out[7] = raw[6];
  raw.copy(out, 8, 8, 16);
  return out;
}

function buildOXIDBindRequest() {
  const oxidUuid = uuidBytes('e1af8308-5d1f-11c9-91a4-08002b14a0fa');
  const ndrUuid = uuidBytes('8a885d04-1ceb-11c9-9fe8-08002b104860');
  const body = Buffer.alloc(12 + 44);
  body.writeUInt16LE(4280, 0);
  body.writeUInt16LE(4280, 2);
  body.writeUInt32LE(0, 4);
  body[8] = 1;
  body[9] = 0;
  body.writeUInt16LE(0, 10);
  let p = 12;
  body.writeUInt16LE(0, p);
  body[p + 2] = 1;
  body[p + 3] = 0;
  oxidUuid.copy(body, p + 4);
  body.writeUInt32LE(3, p + 20);
  ndrUuid.copy(body, p + 24);
  body.writeUInt32LE(2, p + 40);
  const total = 16 + body.length;
  const pdu = Buffer.alloc(total);
  pdu[0] = 5;
  pdu[1] = 0;
  pdu[2] = 0x0b;
  pdu[3] = 0x03;
  pdu[4] = 0x10;
  pdu.writeUInt16LE(total, 8);
  pdu.writeUInt16LE(0, 10);
  pdu.writeUInt32LE(1, 12);
  body.copy(pdu, 16);
  return pdu;
}

function buildRPCRequest(assocGroup, callId) {
  const pdu = Buffer.alloc(24);
  pdu[0] = 5;
  pdu[2] = 0x00;
  pdu[3] = 0x03;
  pdu[4] = 0x10;
  pdu.writeUInt16LE(24, 8);
  pdu.writeUInt16LE(0, 10);
  pdu.writeUInt32LE(callId, 12);
  pdu.writeUInt32LE(0, 16);
  pdu.writeUInt16LE(0, 20);
  pdu.writeUInt16LE(5, 22);
  return pdu;
}

function parseBindAck(pdu) {
  const out = { ptype: pdu.length > 2 ? pdu[2] : 0, result: 0xffff, reason: 0, assocGroup: 0, secAddr: '', maxXmit: 0, maxRecv: 0 };
  if (pdu.length < 16) return out;
  out.ptype = pdu[2];
  if (pdu[2] !== 0x0c) {
    if (pdu[2] === 0x0d && pdu.length >= 18) {
      out.result = 2;
      out.reason = pdu.readUInt16LE(16);
    }
    return out;
  }
  if (pdu.length >= 26) {
    out.maxXmit = pdu.readUInt16LE(16);
    out.maxRecv = pdu.readUInt16LE(18);
    out.assocGroup = pdu.readUInt32LE(20);
    const secLen = pdu.readUInt16LE(24);
    if (26 + secLen <= pdu.length) out.secAddr = pdu.slice(26, 26 + secLen).toString('ascii');
  }
  const ndrUuid = uuidBytes('8a885d04-1ceb-11c9-9fe8-08002b104860');
  const idx = pdu.indexOf(ndrUuid);
  if (idx >= 4) {
    out.result = pdu.readUInt16LE(idx - 4);
    out.reason = pdu.readUInt16LE(idx - 2);
  }
  return out;
}

async function handleOXIDProbe(args) {
  const t0 = Date.now();
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 135);
  const timeoutMs = Math.max(100, Math.min(15000, argInt(args, 't', 3000)));
  const result = {
    action: 'oxid_probe', host, port, status: 'error',
    interface_uuid: 'e1af8308-5d1f-11c9-91a4-08002b14a0fa', interface_version: 3,
    binding_ack_result: 0, server_alive: false, evidence: [], duration_ms: 0,
  };
  const bindReq = buildOXIDBindRequest();
  result.request_hex = hex(bindReq);
  let conn = null;
  try {
    const pair = await connectTCP(host, port, timeoutMs);
    conn = pair.conn;
    pair.sock.write(bindReq);
    const deadline = Date.now() + timeoutMs;
    const hdr = await conn.readExact(16, Math.max(1, deadline - Date.now()));
    const fragLen = hdr.readUInt16LE(8);
    if (fragLen < 16 || fragLen > 65535) throw Object.assign(new Error('invalid DCE/RPC fragment length'), { code: 'EPROTO' });
    const rest = fragLen > 16 ? await conn.readExact(fragLen - 16, Math.max(1, deadline - Date.now())) : Buffer.alloc(0);
    const bindResp = Buffer.concat([hdr, rest]);
    result.response_hex = hex(bindResp);
    const ack = parseBindAck(bindResp);
    result.binding_ack_result = ack.result;
    result.endpoint = ack.secAddr;
    const reasonMap = { 0: 'acceptance', 1: 'user_rejection', 2: 'provider_rejection', 3: 'negotiate_ack', 4: 'address_error', 5: 'protocol_version_mismatch' };
    result.binding_ack_reason = reasonMap[ack.reason] || `reason_${ack.reason}`;
    if (ack.ptype !== 0x0c || ack.result !== 0) {
      result.status = 'dcom_unavailable';
      result.error_code = 'bind_rejected';
      result.error_message = `DCE/RPC bind rejected: ${result.binding_ack_reason}`;
      result.evidence.push(`bind_ack_result=${ack.result}`, `bind_ack_reason=${result.binding_ack_reason}`);
      result.duration_ms = Date.now() - t0;
      return { ok: true, result };
    }
    result.status = 'ok';
    result.endpoint = ack.secAddr || `ncacn_ip_tcp:${host}[${port}]`;
    result.evidence.push(`bind_ack=${result.binding_ack_reason}`, `endpoint=${result.endpoint}`);
    const aliveReq = buildRPCRequest(ack.assocGroup, 2);
    pair.sock.write(aliveReq);
    try {
      const ah = await conn.readExact(16, Math.max(1, deadline - Date.now()));
      const alen = ah.readUInt16LE(8);
      const abody = alen > 16 ? await conn.readExact(alen - 16, Math.max(1, deadline - Date.now())) : Buffer.alloc(0);
      const aliveResp = Buffer.concat([ah, abody]);
      result.evidence.push(`server_alive2_request_hex=${hex(aliveReq)}`);
      result.evidence.push(`server_alive2_response_hex=${hex(aliveResp)}`);
      if (ah[2] === 0x02) {
        result.server_alive = true;
        result.evidence.push(`server_alive2_response_bytes=${aliveResp.length}`);
      } else if (ah[2] === 0x03) {
        result.evidence.push('server_alive2_fault_response=true');
      } else {
        result.evidence.push(`server_alive2_pdu_type=0x${ah[2].toString(16)}`);
      }
    } catch (aliveErr) {
      result.evidence.push(`server_alive2_error=${aliveErr && aliveErr.message ? aliveErr.message : String(aliveErr)}`);
    }
  } catch (err) {
    const ts = transportStatus(err);
    result.status = ts === 'refused' ? 'refused' : (ts === 'timeout' ? 'timeout' : 'error');
    result.error_code = ts === 'refused' ? 'connection_refused' : (ts === 'timeout' ? 'timeout' : 'rpc_error');
    result.error_message = err && err.message ? err.message : String(err);
  } finally {
    if (conn) conn.close();
  }
  result.duration_ms = Date.now() - t0;
  return { ok: true, result };
}

function smb1Header(command, status, flags, flags2, tid, uid, mid) {
  const h = Buffer.alloc(32);
  h.write('\xffSMB', 0, 'binary');
  h[4] = command;
  h.writeUInt32LE(status || 0, 5);
  h[9] = flags;
  h.writeUInt16LE(flags2, 10);
  h.writeUInt16LE(tid || 0, 24);
  h.writeUInt16LE(uid || 0, 28);
  h.writeUInt16LE(mid || 0, 30);
  return h;
}

function ntlmType1() {
  const b = Buffer.alloc(32);
  b.write('NTLMSSP\0', 0, 'ascii');
  b.writeUInt32LE(1, 8);
  b.writeUInt32LE(0xe20882b7, 12);
  b.writeUInt16LE(0, 16);
  b.writeUInt16LE(0, 18);
  b.writeUInt32LE(0, 20);
  return b;
}

function ntlmType3(type2Flags) {
  const b = Buffer.alloc(64);
  b.write('NTLMSSP\0', 0, 'ascii');
  b.writeUInt32LE(3, 8);
  for (let off = 12; off <= 44; off += 8) {
    b.writeUInt16LE(0, off);
    b.writeUInt16LE(0, off + 2);
    b.writeUInt32LE(64, off + 4);
  }
  b.writeUInt32LE((type2Flags | 0x00008000 | 0x00000200 | 0x00000001) >>> 0, 60);
  return b;
}

function buildSessionSetupRequest(mid, blob) {
  const words = Buffer.alloc(24);
  words[0] = 0xff;
  words.writeUInt16LE(0, 2);
  words.writeUInt16LE(4356, 4);
  words.writeUInt16LE(50, 6);
  words.writeUInt16LE(0, 8);
  words.writeUInt32LE(0, 10);
  words.writeUInt16LE(blob.length, 14);
  words.writeUInt32LE(0, 16);
  words.writeUInt32LE(0x80000044, 20);
  const params = Buffer.concat([Buffer.from([12]), words]);
  const bc = Buffer.alloc(2);
  bc.writeUInt16LE(blob.length, 0);
  const header = smb1Header(0x73, 0, 0x18, 0xc853, 0, 0, mid);
  return netbiosFrame(Buffer.concat([header, params, bc, blob]));
}

function buildTreeConnectRequest(mid, uid, tid, host) {
  const words = Buffer.alloc(8);
  words[0] = 0xff;
  words.writeUInt16LE(0, 2);
  words.writeUInt16LE(0, 4);
  words.writeUInt16LE(1, 6);
  const path = Buffer.from(`\\\\${host}\\IPC$\0`, 'latin1');
  const service = Buffer.from('?????\0', 'latin1');
  const data = Buffer.concat([Buffer.from([0]), path, service]);
  const params = Buffer.concat([Buffer.from([4]), words]);
  const bc = Buffer.alloc(2);
  bc.writeUInt16LE(data.length, 0);
  const header = smb1Header(0x75, 0, 0x18, 0xc853, tid, uid, mid);
  return netbiosFrame(Buffer.concat([header, params, bc, data]));
}

function buildPeekTransRequest(mid, uid, tid) {
  const setup = Buffer.from([0x23, 0x00, 0x00, 0x00]);
  const words = Buffer.alloc(28);
  words.writeUInt16LE(0, 0);
  words.writeUInt16LE(0, 2);
  words.writeUInt16LE(0, 4);
  words.writeUInt16LE(0, 6);
  words[8] = 0;
  words[9] = 0;
  words.writeUInt16LE(0, 10);
  words.writeUInt32LE(0, 12);
  words.writeUInt16LE(0, 16);
  words.writeUInt16LE(4, 18);
  words.writeUInt16LE(0, 20);
  words.writeUInt16LE(0, 22);
  words.writeUInt16LE(0, 24);
  words[26] = 2;
  words[27] = 0;
  const header = smb1Header(0x25, 0, 0x18, 0xc853, tid, uid, mid);
  const wc = Buffer.from([16]);
  const paramStart = 32 + 1 + 32 + 2;
  const pad = Buffer.from([0]);
  const paramOffset = paramStart + pad.length;
  const params = Buffer.alloc(4);
  const data = Buffer.from('\\PIPE\\\0', 'latin1');
  const dataOffset = paramOffset + params.length;
  words.writeUInt16LE(4, 18);
  words.writeUInt16LE(paramOffset, 20);
  words.writeUInt16LE(data.length, 22);
  words.writeUInt16LE(dataOffset, 24);
  const bc = Buffer.alloc(2);
  bc.writeUInt16LE(pad.length + params.length + data.length, 0);
  return netbiosFrame(Buffer.concat([header, wc, words, setup, bc, pad, params, data]));
}

function smb1StatusFromFrame(frame) {
  const payload = frame.slice(4);
  if (payload.length < 32) return null;
  return payload.readUInt32LE(5);
}

function smb1Uid(frame) {
  const payload = frame.slice(4);
  if (payload.length < 32) return 0;
  return payload.readUInt16LE(28);
}

function smb1Tid(frame) {
  const payload = frame.slice(4);
  if (payload.length < 32) return 0;
  return payload.readUInt16LE(24);
}

function smb1SecurityBlob(frame) {
  const payload = frame.slice(4);
  if (payload.length < 34) return Buffer.alloc(0);
  const wc = payload[32];
  let off = 33;
  let blobLen = 0;
  if (wc >= 4) {
    blobLen = payload.readUInt16LE(33 + 6);
  }
  off = 33 + wc * 2;
  if (off + 2 > payload.length) return Buffer.alloc(0);
  const byteCount = payload.readUInt16LE(off);
  off += 2;
  if (blobLen <= 0 || blobLen > byteCount) blobLen = byteCount;
  if (off + blobLen > payload.length) blobLen = payload.length - off;
  return payload.slice(off, off + blobLen);
}

function extractNTLMType2(blob) {
  if (!blob || blob.length < 32) return null;
  if (blob.slice(0, 8).toString('ascii') !== 'NTLMSSP\0') return null;
  if (blob.readUInt32LE(8) !== 2) return null;
  const flags = blob.length >= 64 ? blob.readUInt32LE(60) : 0;
  return { flags };
}

function ntStatusName(code) {
  const names = {
    0x00000000: 'STATUS_SUCCESS',
    0xc0000016: 'STATUS_MORE_PROCESSING_REQUIRED',
    0xc0000022: 'STATUS_ACCESS_DENIED',
    0xc0000008: 'STATUS_INVALID_HANDLE',
    0xc0000205: 'STATUS_INSUFF_SERVER_RESOURCES',
    0xc000006d: 'STATUS_LOGON_FAILURE',
    0xc00000bb: 'STATUS_NOT_SUPPORTED',
    0xc000000d: 'STATUS_INVALID_PARAMETER',
  };
  return names[code >>> 0] || `NT_STATUS_0x${(code >>> 0).toString(16).padStart(8, '0')}`;
}

async function handleMS17Probe(args) {
  const t0 = Date.now();
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 445);
  const timeoutMs = Math.max(200, Math.min(15000, argInt(args, 't', 4000)));
  const result = {
    action: 'ms17_probe', host, port, status: 'error', access_denied: false,
    smb1_negotiated: false, session_setup: false, tree_connect: false,
    pipe_probe_sent: false, frames: [], evidence: [], duration_ms: 0,
  };
  let hasNtStatus = false;
  const setNtStatus = (st) => {
    hasNtStatus = true;
    result.nt_status = st;
    result.nt_status_hex = `0x${(st >>> 0).toString(16).padStart(8, '0')}`;
    result.nt_status_name = ntStatusName(st);
  };
  let conn = null;
  let sock = null;
  let uid = 0;
  let tid = 0;
  let mid = 1;
  const deadline = Date.now() + timeoutMs;
  const remaining = () => Math.max(1, deadline - Date.now());
  try {
    const pair = await connectTCP(host, port, timeoutMs);
    conn = pair.conn;
    sock = pair.sock;
    const negReq = smb1NegotiateRequest(mid++);
    sock.write(negReq);
    const negResp = await readNetbiosFrame(conn, remaining());
    const negStatus = smb1StatusFromFrame(negResp) ?? 0xffffffff;
    const negPayload = negResp.slice(4);
    const negParsed = parseSMB1Negotiate(negPayload);
    setNtStatus(negStatus);
    result.frames.push({ step: 'negotiate', request_hex: hex(negReq), response_hex: hex(negResp), status: negStatus, status_hex: `0x${negStatus.toString(16).padStart(8, '0')}`, detail: ntStatusName(negStatus) });
    result.request_hex = hex(negReq);
    result.response_hex = hex(negResp);
    if (negStatus !== 0 || !negParsed) {
      const disabled = (negStatus >>> 0) === 0xc00000bb || negResp.slice(4, 8).toString('binary') !== '\xffSMB';
      result.status = disabled ? 'smb1_disabled' : 'inconclusive';
      result.vulnerable = false;
      result.evidence.push(`SMB1 negotiate failed: ${result.nt_status_name}`);
      if (disabled) result.evidence.push('SMB1 dialect negotiation unavailable or rejected');
      result.duration_ms = Date.now() - t0;
      return { ok: true, result };
    }
    result.smb1_negotiated = true;
    result.evidence.push('SMB1 negotiate succeeded with dialect NT LM 0.12');
    const type1 = ntlmType1();
    const ss1Req = buildSessionSetupRequest(mid++, type1);
    sock.write(ss1Req);
    const ss1Resp = await readNetbiosFrame(conn, remaining());
    const ss1Status = smb1StatusFromFrame(ss1Resp) ?? 0xffffffff;
    setNtStatus(ss1Status);
    result.frames.push({ step: 'session_setup_negotiate', request_hex: hex(ss1Req), response_hex: hex(ss1Resp), status: ss1Status, status_hex: `0x${(ss1Status >>> 0).toString(16).padStart(8, '0')}`, detail: ntStatusName(ss1Status) });
    uid = smb1Uid(ss1Resp);
    const blob2 = smb1SecurityBlob(ss1Resp);
    const type2 = extractNTLMType2(blob2);
    if (!type2 || ((ss1Status >>> 0) !== 0 && (ss1Status >>> 0) !== 0xc0000016)) {
      result.status = 'inconclusive';
      result.vulnerable = false;
      result.evidence.push(`NTLMSSP challenge unavailable or session setup rejected: ${result.nt_status_name}`);
      result.duration_ms = Date.now() - t0;
      return { ok: true, result };
    }
    const type3 = ntlmType3(type2.flags);
    const ss2Req = buildSessionSetupRequest(mid++, type3);
    sock.write(ss2Req);
    const ss2Resp = await readNetbiosFrame(conn, remaining());
    const ss2Status = smb1StatusFromFrame(ss2Resp) ?? 0xffffffff;
    setNtStatus(ss2Status);
    result.frames.push({ step: 'session_setup_authenticate', request_hex: hex(ss2Req), response_hex: hex(ss2Resp), status: ss2Status, status_hex: `0x${(ss2Status >>> 0).toString(16).padStart(8, '0')}`, detail: ntStatusName(ss2Status) });
    uid = smb1Uid(ss2Resp) || uid;
    if ((ss2Status >>> 0) !== 0) {
      result.status = 'inconclusive';
      result.vulnerable = false;
      result.access_denied = (ss2Status >>> 0) === 0xc0000022;
      result.evidence.push(`anonymous NTLMSSP session setup failed: ${result.nt_status_name}`);
      result.duration_ms = Date.now() - t0;
      return { ok: true, result };
    }
    result.session_setup = true;
    result.evidence.push('anonymous NTLMSSP session established');
    const tcReq = buildTreeConnectRequest(mid++, uid, 0, host);
    sock.write(tcReq);
    const tcResp = await readNetbiosFrame(conn, remaining());
    const tcStatus = smb1StatusFromFrame(tcResp) ?? 0xffffffff;
    setNtStatus(tcStatus);
    result.frames.push({ step: 'tree_connect_ipc', request_hex: hex(tcReq), response_hex: hex(tcResp), status: tcStatus, status_hex: `0x${(tcStatus >>> 0).toString(16).padStart(8, '0')}`, detail: ntStatusName(tcStatus) });
    tid = smb1Tid(tcResp);
    if ((tcStatus >>> 0) !== 0) {
      result.status = 'inconclusive';
      result.vulnerable = false;
      result.access_denied = (tcStatus >>> 0) === 0xc0000022;
      result.evidence.push(`IPC$ tree connect failed: ${result.nt_status_name}`);
      result.duration_ms = Date.now() - t0;
      return { ok: true, result };
    }
    result.tree_connect = true;
    result.evidence.push('IPC$ tree connected');
    const peekReq = buildPeekTransRequest(mid++, uid, tid);
    sock.write(peekReq);
    result.pipe_probe_sent = true;
    const peekResp = await readNetbiosFrame(conn, remaining());
    const peekStatus = smb1StatusFromFrame(peekResp) ?? 0xffffffff;
    setNtStatus(peekStatus);
    result.frames.push({ step: 'peek_named_pipe', request_hex: hex(peekReq), response_hex: hex(peekResp), status: peekStatus, status_hex: `0x${(peekStatus >>> 0).toString(16).padStart(8, '0')}`, detail: ntStatusName(peekStatus) });
    result.request_hex = hex(peekReq);
    result.response_hex = hex(peekResp);
    if ((peekStatus >>> 0) === 0xc0000205) {
      result.status = 'vulnerable';
      result.vulnerable = true;
      result.evidence.push('PeekNamedPipe transaction returned STATUS_INSUFF_SERVER_RESOURCES (MS17-010 vulnerable response)');
    } else if ((peekStatus >>> 0) === 0xc0000022) {
      result.status = 'patched';
      result.vulnerable = false;
      result.access_denied = true;
      result.evidence.push('PeekNamedPipe transaction returned STATUS_ACCESS_DENIED (MS17-010 patched response)');
    } else if ((peekStatus >>> 0) === 0xc0000008) {
      result.status = 'patched';
      result.vulnerable = false;
      result.evidence.push('PeekNamedPipe transaction returned STATUS_INVALID_HANDLE (MS17-010 patched response)');
    } else {
      result.status = 'inconclusive';
      result.vulnerable = false;
      result.evidence.push(`PeekNamedPipe transaction returned ${result.nt_status_name}; classification inconclusive`);
    }
  } catch (err) {
    const ts = transportStatus(err);
    const errCodeRaw = err && err.code ? String(err.code) : '';
    const isResolve = errCodeRaw === 'ENOTFOUND' || errCodeRaw === 'EAI_AGAIN' || errCodeRaw === 'EAI_NONAME' || errCodeRaw === 'EAI_FAIL' || errCodeRaw === 'EAI_NODATA';
    if (result.smb1_negotiated && !result.pipe_probe_sent && ts === 'timeout') {
      result.status = 'timeout';
    } else if (ts === 'refused') {
      result.status = 'refused';
    } else if (ts === 'timeout') {
      result.status = 'timeout';
    } else if (result.frames.length === 0) {
      result.status = 'error';
    } else {
      result.status = 'inconclusive';
      if (hasNtStatus) result.vulnerable = false;
    }
    if (!hasNtStatus) {
      delete result.nt_status;
      delete result.nt_status_hex;
      delete result.nt_status_name;
      delete result.vulnerable;
    }
    result.error_code = ts === 'refused' ? 'connection_refused' : (ts === 'timeout' ? 'timeout' : (isResolve ? 'resolve_failed' : 'smb_error'));
    result.error_message = err && err.message ? err.message : String(err);
    result.evidence.push(`transport error: ${result.error_message}`);
  } finally {
    if (conn) conn.close();
  }
  result.duration_ms = Date.now() - t0;
  return { ok: true, result };
}

function clampInt(value, low, high) {
  if (value < low) return low;
  if (value > high) return high;
  return value;
}

function tcpConnectFailure(err) {
  const code = err && err.code ? String(err.code) : '';
  const message = err && err.message ? err.message : String(err);
  if (code === 'ECONNREFUSED') return { status: 'refused', error_code: 'connection_refused', error_message: message };
  if (code === 'ETIMEDOUT' || code === 'ESOCKETTIMEDOUT') return { status: 'timeout', error_code: 'timeout', error_message: message };
  if (code === 'ENOTFOUND' || code === 'EAI_AGAIN' || code === 'EAI_NONAME' || code === 'EAI_FAIL' || code === 'EAI_NODATA') {
    return { status: 'resolve_failed', error_code: 'resolve_failed', error_message: message };
  }
  if (code === 'EACCES' || code === 'EPERM') return { status: 'error', error_code: 'permission_denied', error_message: message };
  if (code === 'EHOSTUNREACH' || code === 'ENETUNREACH' || code === 'ENETDOWN' || code === 'EHOSTDOWN') {
    return { status: 'error', error_code: 'no_route', error_message: message };
  }
  return { status: 'error', error_code: 'connect_failed', error_message: message };
}

async function handleTCPProbe(args) {
  const host = argStr(args, 'h', '').trim();
  const port = argInt(args, 'p', 0);
  const payloadHex = argStr(args, 'ph', '');
  const readResponse = argBool(args, 'rr', true);
  const timeoutMs = clampInt(argInt(args, 't', 3000), 100, 15000);
  const maxBytes = clampInt(argInt(args, 'm', 8192), 64, 65536);
  if (!host) return { ok: false, error_code: 'invalid_host', error_message: 'host is required' };
  if (port < 1 || port > 65535) return { ok: false, error_code: 'invalid_port', error_message: 'port is required' };
  const decoded = decodeStrictHexPayload(payloadHex);
  if (!decoded.ok) return { ok: false, error_code: 'invalid_payload', error_message: 'payload hex is invalid' };
  const payload = decoded.payload;
  if (payload.length > 1048576) return { ok: false, error_code: 'invalid_payload', error_message: 'payload exceeds maximum (1048576 bytes)' };
  const t0 = Date.now();
  const result = {
    action: 'tcp_probe', host, port, status: 'error', reachable: false, connected: false,
    latency_ms: 0, local_address: '', sent_hex: hex(payload), sent_bytes: payload.length, read_response: readResponse,
    response_hex: '', response_base64: '', response_text: '', response_bytes: 0, response_truncated: false, duration_ms: 0,
  };
  let sock;
  let conn;
  try {
    const connected = await connectTCP(host, port, timeoutMs);
    sock = connected.sock;
    conn = connected.conn;
  } catch (err) {
    const failure = tcpConnectFailure(err);
    result.status = failure.status;
    result.error_code = failure.error_code;
    result.error_message = failure.error_message;
    result.latency_ms = Date.now() - t0;
    result.duration_ms = Date.now() - t0;
    return { ok: true, result };
  }
  result.status = 'connected';
  result.reachable = true;
  result.connected = true;
  result.latency_ms = Date.now() - t0;
  try {
    const localAddr = sock.localAddress ? String(sock.localAddress) : '';
    const localPort = sock.localPort ? Number(sock.localPort) : 0;
    if (localAddr && localPort > 0) result.local_address = `${localAddr}:${localPort}`;
  } catch (_) {}
  try {
    if (payload.length > 0) {
      try {
        await new Promise((resolve, reject) => {
          sock.write(payload, (err) => err ? reject(err) : resolve());
        });
      } catch (err) {
        result.error_code = 'write_failed';
        result.error_message = err && err.message ? err.message : String(err);
        result.duration_ms = Date.now() - t0;
        return { ok: true, result };
      }
    }
    if (readResponse) {
      const remaining = timeoutMs - (Date.now() - t0);
      if (remaining <= 0) {
        result.error_code = 'read_timeout';
        result.error_message = `timed out waiting for response after ${timeoutMs} ms`;
      } else {
        const readResult = await conn.readUpTo(maxBytes, remaining);
        const data = readResult.data || Buffer.alloc(0);
        result.response_hex = hex(data);
        result.response_base64 = data.toString('base64');
        result.response_text = textOf(data);
        result.response_bytes = data.length;
        result.response_truncated = !!readResult.truncated;
        if (readResult.reason === 'timeout') {
          if (data.length === 0) {
            result.error_code = 'read_timeout';
            result.error_message = `timed out waiting for response after ${timeoutMs} ms`;
          }
        } else if (readResult.reason === 'error') {
          result.error_code = 'read_failed';
          result.error_message = readResult.err && readResult.err.message ? readResult.err.message : String(readResult.err || 'read failed');
        }
      }
    }
  } finally {
    if (conn) conn.close();
  }
  result.duration_ms = Date.now() - t0;
  return { ok: true, result };
}

function runPingCommand(cmd, args, timeoutMs) {
  return new Promise((resolve) => {
    let settled = false;
    let timedOut = false;
    let capture = Buffer.alloc(0);
    let timer = null;
    let graceTimer = null;
    let child = null;
    const finish = (value) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      if (graceTimer) clearTimeout(graceTimer);
      resolve(value);
    };
    const append = (chunk) => {
      if (!chunk || capture.length >= 16384) return;
      const room = 16384 - capture.length;
      capture = Buffer.concat([capture, Buffer.from(chunk).slice(0, room)]);
    };
    try {
      child = childProcess.spawn(cmd, args, { stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
    } catch (err) {
      resolve({ spawnError: err });
      return;
    }
    if (child.stdout) child.stdout.on('data', append);
    if (child.stderr) child.stderr.on('data', append);
    timer = setTimeout(() => {
      timedOut = true;
      try { child.kill(); } catch (_) {}
      graceTimer = setTimeout(() => {
        finish({ exitCode: null, output: capture.toString('utf8'), timedOut: true });
      }, 350);
    }, Math.max(1, timeoutMs));
    child.once('error', (err) => {
      if (timedOut) return;
      finish({ spawnError: err });
    });
    child.once('close', (code) => {
      finish({ exitCode: typeof code === 'number' ? code : null, output: capture.toString('utf8'), timedOut });
    });
  });
}

function pingSucceeded(exitCode, lowerOutput) {
  if (lowerOutput.indexOf('ttl=') >= 0 || lowerOutput.indexOf('bytes from') >= 0) return true;
  if (exitCode === 0) {
    if (lowerOutput.indexOf('unreachable') >= 0) return false;
    if (lowerOutput.indexOf('100% packet loss') >= 0) return false;
    if (lowerOutput.indexOf('100% loss') >= 0) return false;
    return true;
  }
  return false;
}

function pingResolveFailure(lowerOutput) {
  const markers = [
    'unknown host', 'cannot resolve', 'name or service not known', 'nodename nor servname',
    'could not find host', 'no such host', 'temporary failure in name resolution',
    'unable to resolve', 'bad address',
  ];
  return markers.some((marker) => lowerOutput.indexOf(marker) >= 0);
}

function pingCommandUnavailable(outcome) {
  if (outcome.spawnError) {
    const code = outcome.spawnError.code ? String(outcome.spawnError.code) : '';
    return code === 'ENOENT';
  }
  if (outcome.exitCode === 127) return true;
  if (process.platform === 'win32' && outcome.exitCode === 9009) return true;
  const lower = String(outcome.output || '').toLowerCase();
  if (lower.indexOf('ttl=') >= 0 || lower.indexOf('bytes from') >= 0) return false;
  if (lower.indexOf('not recognized') >= 0 || lower.indexOf('command not found') >= 0 || lower.indexOf('no such file or directory') >= 0) return true;
  return /(^|[^a-z])ping(\.exe)?:\s*not found/.test(lower) || lower.indexOf('ping not found') >= 0;
}

function hostResolveFails(host) {
  return new Promise((resolve) => {
    let settled = false;
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      resolve(false);
    }, 1000);
    dns.lookup(host, (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve(!!err);
    });
  });
}

async function icmpTcpEchoFallback(host, timeoutMs, overallT0) {
  const started = Date.now();
  const remaining = Math.max(1, timeoutMs - (Date.now() - overallT0));
  const result = {
    action: 'icmp_probe', host, status: 'unreachable', reachable: false, method: 'tcp_echo',
    output: '', output_truncated: false, latency_ms: 0, duration_ms: 0,
  };
  try {
    const connected = await connectTCP(host, 7, remaining);
    connected.conn.close();
    result.status = 'reachable';
    result.reachable = true;
    result.latency_ms = Date.now() - started;
  } catch (err) {
    result.latency_ms = Date.now() - started;
    const failure = tcpConnectFailure(err);
    if (failure.status === 'refused') {
      result.status = 'reachable';
      result.reachable = true;
      result.method = 'tcp_rst';
      result.output = `TCP port 7 returned connection refused (TCP RST), confirming host stack is reachable (${failure.error_message})`;
    } else if (failure.status === 'resolve_failed') {
      result.status = 'resolve_failed';
      result.error_code = 'resolve_failed';
      result.error_message = failure.error_message;
    } else if (failure.status === 'timeout') {
      result.status = 'timeout';
      result.error_code = 'timeout';
      result.error_message = failure.error_message;
    } else {
      result.status = 'unreachable';
      result.error_code = 'unreachable';
      result.error_message = failure.error_message;
    }
  }
  result.duration_ms = Date.now() - overallT0;
  return result;
}

async function handleICMPProbe(args) {
  const host = argStr(args, 'h', '').trim();
  const timeoutMs = clampInt(argInt(args, 't', 3000), 100, 15000);
  if (!host) return { ok: false, error_code: 'invalid_host', error_message: 'host is required' };
  const t0 = Date.now();
  const seconds = Math.max(1, Math.ceil(timeoutMs / 1000));
  const platform = process.platform;
  let pingArgs;
  if (platform === 'win32') {
    pingArgs = ['-n', '1', '-w', String(timeoutMs), host];
  } else if (platform === 'darwin' || platform === 'freebsd' || platform === 'openbsd' || platform === 'netbsd') {
    pingArgs = ['-c', '1', '-t', String(seconds), host];
  } else {
    pingArgs = ['-c', '1', '-W', String(seconds), host];
  }
  const outcome = await runPingCommand('ping', pingArgs, timeoutMs);
  if (pingCommandUnavailable(outcome)) {
    const fallback = await icmpTcpEchoFallback(host, timeoutMs, t0);
    return { ok: true, result: fallback };
  }
  let output = String(outcome.output || '').trim();
  let outputTruncated = false;
  if (output.length > 2000) {
    output = output.slice(0, 2000);
    outputTruncated = true;
  }
  const lower = output.toLowerCase();
  const latency = Date.now() - t0;
  const result = {
    action: 'icmp_probe', host, status: 'unreachable', reachable: false, method: 'system_ping',
    output, output_truncated: outputTruncated, latency_ms: latency, duration_ms: latency,
  };
  if (!outcome.timedOut && outcome.exitCode !== null && outcome.exitCode !== undefined) result.exit_code = outcome.exitCode;
  if (!outcome.timedOut && pingSucceeded(outcome.exitCode, lower)) {
    result.status = 'reachable';
    result.reachable = true;
    return { ok: true, result };
  }
  if (outcome.timedOut) {
    result.status = 'timeout';
    result.error_code = 'timeout';
    result.error_message = `ping did not complete within ${timeoutMs} ms`;
    return { ok: true, result };
  }
  if (pingResolveFailure(lower) || await hostResolveFails(host)) {
    result.status = 'resolve_failed';
    result.error_code = 'resolve_failed';
    result.error_message = output.length > 0 ? output.slice(0, 400) : 'host could not be resolved';
    return { ok: true, result };
  }
  result.status = 'unreachable';
  result.error_code = 'unreachable';
  result.error_message = output.length > 0 ? output.slice(0, 400) : `ping exit code ${outcome.exitCode}`;
  return { ok: true, result };
}

module.exports = {
  async exec(args) {
    const t0 = Date.now();
    const action = argStr(args, 'a', '').trim();
    let out;
    try {
      switch (action) {
        case 'dns_query': out = await handleDNSQuery(args); break;
        case 'dns_bulk': out = await handleDNSBulk(args); break;
        case 'udp_probe': out = await handleUDPProbe(args); break;
        case 'tcp_probe': out = await handleTCPProbe(args); break;
        case 'icmp_probe': out = await handleICMPProbe(args); break;
        case 'smb_probe': out = await handleSMBProbe(args); break;
        case 'netbios_probe': out = await handleNetBIOSProbe(args); break;
        case 'oxid_probe': out = await handleOXIDProbe(args); break;
        case 'ms17_probe': out = await handleMS17Probe(args); break;
        default:
          return { ok: '0', error_code: 'invalid_action', error_message: `unsupported action ${action || '(empty)'}` };
      }
    } catch (err) {
      return { ok: '0', error_code: 'recon_failed', error_message: err && err.message ? err.message : String(err) };
    }
    if (!out.ok) {
      return { ok: '0', error_code: out.error_code || 'recon_failed', error_message: out.error_message || out.error_code || 'recon failed' };
    }
    const result = Object.assign({}, out.result, { action });
    return {
      ok: '1',
      action,
      result: JSON.stringify(result),
      ms: String(Date.now() - t0),
      b: 'node',
    };
  },
  close() {},
};
