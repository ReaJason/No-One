'use strict';

/**
 * NoOne Official Risk Port Scan Plugin (net.port_scan v1.0.0) for Node.js 16+.
 * Zero external dependencies; uses built-in net module with event-driven concurrent probing.
 */
const net = require('net');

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

    return {
      ok: '1',
      o: packed,
      n: String(checked),
      ms: String(Date.now() - t0),
      b: 'net',
    };
  },
  close() {},
};
