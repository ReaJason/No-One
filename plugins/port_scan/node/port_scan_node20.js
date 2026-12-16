'use strict';

const net = require('net');

function argStr(args, key, fallback) {
  const val = args && args[key];
  if (val === undefined || val === null) return fallback;
  return Buffer.isBuffer(val) ? (val.length ? val.toString('utf8') : fallback) : String(val);
}

function argInt(args, key, fallback) {
  const val = args && args[key];
  if (typeof val === 'number' && Number.isFinite(val)) return val | 0;
  if (typeof val === 'bigint') return Number(val);
  const parsed = parseInt(argStr(args, key, '').trim(), 10);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function parsePorts(args) {
  const raw = args && args.p;
  if (Buffer.isBuffer(raw) && raw.length >= 2 && (raw.length & 1) === 0) {
    const ports = [];
    for (let i = 0; i < raw.length; i += 2) {
      const port = raw.readUInt16BE(i);
      if (port >= 1 && port <= 65535) ports.push(port);
    }
    return ports;
  }
  const csv = argStr(args, 'ports', '').trim();
  if (!csv) return [];
  const ports = [];
  for (const tok of csv.split(/[\s,]+/)) {
    const port = parseInt(tok, 10);
    if (Number.isFinite(port) && port >= 1 && port <= 65535) ports.push(port);
  }
  return ports;
}

function probePort(ip, port, timeoutMs) {
  return new Promise((resolve) => {
    let settled = false;
    const sock = new net.Socket();
    const done = (isOpen) => {
      if (settled) return;
      settled = true;
      sock.removeAllListeners();
      sock.destroy();
      resolve(isOpen);
    };
    sock.setTimeout(timeoutMs);
    sock.once('connect', () => done(true));
    sock.once('timeout', () => done(false));
    sock.once('error', () => done(false));
    try {
      sock.connect(port, ip);
    } catch (_) {
      done(false);
    }
  });
}

module.exports = {
  async exec(args) {
    const startedAt = Date.now();
    const ip = argStr(args, 'ip', '').trim();
    if (!ip) return { ok: '0', error_code: 'invalid_ip', error_message: 'ip is required' };
    const ports = parsePorts(args);
    if (!ports.length) return { ok: '0', error_code: 'invalid_ports', error_message: 'ports list is required' };
    if (ports.length > 1024) return { ok: '0', error_code: 'invalid_ports', error_message: 'too many ports' };

    const timeoutMs = Math.max(100, Math.min(5000, argInt(args, 't', 800)));
    const concurrency = Math.max(1, Math.min(128, Math.min(ports.length, argInt(args, 'c', 64))));
    const deadline = startedAt + Math.max(500, Math.min(25000, argInt(args, 'd', 15000)));

    const openPorts = [];
    let nextIdx = 0;
    let checked = 0;

    async function worker() {
      while (nextIdx < ports.length) {
        const remaining = deadline - Date.now();
        if (remaining <= 0) break;
        const port = ports[nextIdx++];
        const isOpen = await probePort(ip, port, Math.min(timeoutMs, Math.max(50, remaining)));
        checked++;
        if (isOpen) openPorts.push(port);
      }
    }

    await Promise.all(Array.from({ length: concurrency }, worker));

    const packed = Buffer.allocUnsafe(openPorts.length * 2);
    for (let i = 0; i < openPorts.length; i++) packed.writeUInt16BE(openPorts[i], i * 2);

    return {
      ok: '1',
      o: packed,
      n: String(checked),
      ms: String(Date.now() - startedAt),
      b: 'net',
    };
  },
  close() {},
};
