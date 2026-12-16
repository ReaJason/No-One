'use strict';

const fs = require('fs');
const zlib = require('zlib');

const MAX_PROCS = 2048;
const MAX_PORTS = 4096;
const MAX_CMDLINE_BYTES = 4096;
const MAX_PROC_TEXT_BYTES = 2 * 1024 * 1024;

function argStr(args, key, fallback) {
  const val = args && args[key];
  if (val === undefined || val === null) return fallback;
  return Buffer.isBuffer(val) ? (val.length ? val.toString('utf8') : fallback) : String(val);
}

function readHead(filePath, maxBytes) {
  let fd;
  try {
    fd = fs.openSync(filePath, 'r');
    const buf = Buffer.allocUnsafe(maxBytes);
    let total = 0;
    while (total < maxBytes) {
      const n = fs.readSync(fd, buf, total, maxBytes - total, null);
      if (n <= 0) break;
      total += n;
    }
    return total > 0 ? buf.subarray(0, total) : null;
  } catch (_) {
    return null;
  } finally {
    if (fd !== undefined) {
      try { fs.closeSync(fd); } catch (_) {}
    }
  }
}

function collectLinuxProc(wantProc, wantNet) {
  const netRows = [];
  const needInodes = new Set();
  let truncated = false;

  if (wantNet) {
    const netFiles = [
      ['t', '/proc/net/tcp'],
      ['t6', '/proc/net/tcp6'],
      ['u', '/proc/net/udp'],
      ['u6', '/proc/net/udp6'],
    ];
    for (const [proto, filePath] of netFiles) {
      let raw = '';
      try { raw = fs.readFileSync(filePath, 'utf8'); } catch (_) { continue; }
      const lines = raw.split('\n');
      for (let i = 1; i < lines.length; i++) {
        const line = lines[i].trim();
        if (!line) continue;
        const cols = line.split(/\s+/);
        if (cols.length < 10) continue;
        if (netRows.length >= MAX_PORTS) { truncated = true; break; }
        const ino = cols[9];
        netRows.push([proto, cols[1], cols[2], cols[3], ino]);
        if (ino !== '0') needInodes.add(ino);
      }
    }
  }

  const inodeToPid = new Map();
  const usedUids = new Set();
  const procLines = [];
  let procBytes = 0;
  let entries = [];
  let procErr = '';
  try {
    entries = fs.readdirSync('/proc');
  } catch (e) {
    procErr = e && e.message ? e.message : String(e);
  }

  for (let i = 0; i < entries.length; i++) {
    const pid = entries[i];
    if (!/^\d+$/.test(pid)) continue;
    const dir = '/proc/' + pid;
    if (wantProc) {
      if (procLines.length < MAX_PROCS && procBytes < MAX_PROC_TEXT_BYTES) {
        const stBuf = readHead(dir + '/status', 2048);
        if (stBuf) {
          let name = '';
          let state = '';
          let ppid = '0';
          let uid = '';
          let rss = '0';
          for (const line of stBuf.toString('utf8').split('\n')) {
            if (line.startsWith('Name:')) name = line.slice(5).trim().replace(/[\t\r\n]/g, ' ');
            else if (line.startsWith('State:')) { const v = line.slice(6).trim(); if (v) state = v[0]; }
            else if (line.startsWith('PPid:')) ppid = line.slice(5).trim();
            else if (line.startsWith('Uid:')) { const u = line.slice(4).trim().split(/\s+/)[0]; if (u) uid = u; }
            else if (line.startsWith('VmRSS:')) { const r = line.slice(6).trim().split(/\s+/)[0]; if (r) rss = r; }
          }
          if (uid) usedUids.add(uid);
          const cmdBuf = readHead(dir + '/cmdline', MAX_CMDLINE_BYTES);
          const cmd = cmdBuf ? cmdBuf.toString('utf8').replace(/[\0\t\r\n]+/g, ' ').trim() : '';
          const line = `${pid}\t${ppid}\t${uid}\t${state}\t${rss}\t${name}\t${cmd}`;
          procLines.push(line);
          procBytes += Buffer.byteLength(line, 'utf8') + 1;
        }
      } else {
        truncated = true;
      }
    }
    if (needInodes.size > 0 && inodeToPid.size < needInodes.size) {
      let fds = null;
      try { fds = fs.readdirSync(dir + '/fd'); } catch (_) {}
      if (fds) {
        for (let k = 0; k < fds.length; k++) {
          let target;
          try { target = fs.readlinkSync(dir + '/fd/' + fds[k]); } catch (_) { continue; }
          const idx = target.indexOf('socket:[');
          if (idx < 0) continue;
          const end = target.indexOf(']', idx + 8);
          if (end <= idx + 8) continue;
          const ino = target.slice(idx + 8, end);
          if (needInodes.has(ino) && !inodeToPid.has(ino)) inodeToPid.set(ino, pid);
        }
      }
    }
  }

  const netLines = netRows.map((row) => `${row[0]}\t${row[1]}\t${row[2]}\t${row[3]}\t${inodeToPid.get(row[4]) || '0'}`);
  let uidText = '';
  if (usedUids.size > 0) {
    try {
      const uLines = [];
      for (const line of fs.readFileSync('/etc/passwd', 'utf8').split('\n')) {
        const cols = line.split(':');
        if (cols.length >= 3 && usedUids.has(cols[2])) uLines.push(`${cols[2]}\t${cols[0]}`);
      }
      if (uLines.length) uidText = uLines.join('\n') + '\n';
    } catch (_) {}
  }

  return {
    procText: procLines.length ? procLines.join('\n') + '\n' : '',
    netText: netLines.length ? netLines.join('\n') + '\n' : '',
    uidText,
    truncated,
    procErr,
  };
}

module.exports = {
  exec(args) {
    const startedAt = Date.now();
    let mode = argStr(args, 'm', 'all').trim().toLowerCase();
    if (mode !== 'proc' && mode !== 'net') mode = 'all';
    const wantProc = mode !== 'net';
    const wantNet = mode !== 'proc';

    const res = collectLinuxProc(wantProc, wantNet);
    if (wantProc && !res.procText && res.procErr && (!wantNet || !res.netText)) {
      return { ok: '0', error_code: 'collect_failed', error_message: res.procErr };
    }

    let pBuf = Buffer.from(wantProc ? res.procText : '', 'utf8');
    let nBuf = Buffer.from(wantNet ? res.netText : '', 'utf8');
    let zFlag = '0';
    if (pBuf.length + nBuf.length > 512) {
      const zp = pBuf.length ? zlib.gzipSync(pBuf) : pBuf;
      const zn = nBuf.length ? zlib.gzipSync(nBuf) : nBuf;
      if (zp.length + zn.length < pBuf.length + nBuf.length) {
        pBuf = zp;
        nBuf = zn;
        zFlag = 'g';
      }
    }

    const out = {
      ok: '1',
      os: 'linux',
      pf: wantProc ? 'lp' : '',
      nf: wantNet ? 'ln' : '',
      p: pBuf,
      n: nBuf,
      z: zFlag,
      b: 'procfs',
      ms: String(Date.now() - startedAt),
    };
    if (res.uidText) out.u = res.uidText;
    if (res.truncated) out.tr = '1';
    return out;
  },
  close() {},
};
