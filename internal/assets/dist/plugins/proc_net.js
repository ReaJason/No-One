'use strict';

/**
 * NoOne Process & Port Collector Plugin (sys.proc_net v1.0.0) for Node.js 16+.
 * Zero external dependencies; Linux uses direct /proc single-pass reads, Windows/Unix fall back to CLI.
 */
const fs = require('fs');
const childProcess = require('child_process');
const zlib = require('zlib');

const DEF_TIMEOUT_MS = 8000;
const MAX_TIMEOUT_MS = 20000;
const MAX_PROCS = 2048;
const MAX_PORTS = 4096;
const MAX_CMD_BYTES = 1024 * 1024;
const MAX_CMDLINE_BYTES = 4096;
const MAX_PROC_TEXT_BYTES = 2 * 1024 * 1024;

function argStr(args, key, def) {
  const v = args && args[key];
  if (v === undefined || v === null) return def;
  return Buffer.isBuffer(v) ? (v.length ? v.toString('utf8') : def) : String(v);
}

function argInt(args, key, def) {
  const v = args && args[key];
  if (typeof v === 'number' && Number.isFinite(v)) return v | 0;
  const n = parseInt(argStr(args, key, '').trim(), 10);
  return Number.isFinite(n) ? n : def;
}

function readHead(path, maxBytes) {
  let fd;
  try {
    fd = fs.openSync(path, 'r');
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
    if (fd !== undefined) { try { fs.closeSync(fd); } catch (_) {} }
  }
}

function execCmd(bin, argv, timeoutMs, allowExitOneEmpty) {
  const res = childProcess.spawnSync(bin, argv, {
    timeout: timeoutMs,
    maxBuffer: MAX_CMD_BYTES * 2,
    windowsHide: true,
    encoding: 'utf8',
  });
  if (res.error) return { out: '', err: res.error.message || String(res.error) };
  const out = typeof res.stdout === 'string' ? res.stdout.slice(0, MAX_CMD_BYTES) : '';
  const stderr = typeof res.stderr === 'string' ? res.stderr.trim().slice(0, 512) : '';
  if (res.signal) {
    return { out: '', err: 'command terminated by signal ' + res.signal + (stderr ? ': ' + stderr : '') };
  }
  if (typeof res.status === 'number' && res.status !== 0) {
    if (allowExitOneEmpty && res.status === 1 && !out && !stderr) {
      return { out: '', err: '' };
    }
    return { out: '', err: 'command exited with code ' + res.status + (stderr ? ': ' + stderr : '') };
  }
  return { out, err: '' };
}

function collectLinuxProc(wantProc, wantNet) {
  const netRows = [];
  const needInodes = new Set();
  let truncated = false;

  if (wantNet) {
    const files = [['t', '/proc/net/tcp'], ['t6', '/proc/net/tcp6'], ['u', '/proc/net/udp'], ['u6', '/proc/net/udp6']];
    for (const [proto, filePath] of files) {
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
  try { entries = fs.readdirSync('/proc'); } catch (_) {}

  for (let i = 0; i < entries.length; i++) {
    const pid = entries[i];
    if (!/^\d+$/.test(pid)) continue;
    const dir = '/proc/' + pid;
    if (wantProc) {
      if (procLines.length < MAX_PROCS && procBytes < MAX_PROC_TEXT_BYTES) {
        const stBuf = readHead(dir + '/status', 2048);
        if (stBuf) {
          const st = stBuf.toString('utf8');
          let name = '', state = '', ppid = '0', uid = '', rss = '0';
          for (const l of st.split('\n')) {
            if (l.startsWith('Name:')) name = l.slice(5).trim().replace(/[\t\r\n]/g, ' ');
            else if (l.startsWith('State:')) { const v = l.slice(6).trim(); if (v) state = v[0]; }
            else if (l.startsWith('PPid:')) ppid = l.slice(5).trim();
            else if (l.startsWith('Uid:')) { const u = l.slice(4).trim().split(/\s+/)[0]; if (u) uid = u; }
            else if (l.startsWith('VmRSS:')) { const r = l.slice(6).trim().split(/\s+/)[0]; if (r) rss = r; }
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
      let fds;
      try { fds = fs.readdirSync(dir + '/fd'); } catch (_) { fds = null; }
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

  const netLines = netRows.map((r) => `${r[0]}\t${r[1]}\t${r[2]}\t${r[3]}\t${inodeToPid.get(r[4]) || '0'}`);
  let uidText = '';
  if (usedUids.size > 0) {
    try {
      const pwRaw = fs.readFileSync('/etc/passwd', 'utf8');
      const uLines = [];
      for (const l of pwRaw.split('\n')) {
        const cols = l.split(':');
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
  };
}

module.exports = {
  exec(args) {
    const t0 = Date.now();
    let mode = argStr(args, 'm', 'all').trim().toLowerCase();
    if (mode !== 'proc' && mode !== 'net') mode = 'all';
    const timeoutMs = Math.max(1000, Math.min(MAX_TIMEOUT_MS, argInt(args, 't', DEF_TIMEOUT_MS)));
    const wantProc = mode !== 'net';
    const wantNet = mode !== 'proc';

    const isWin = process.platform === 'win32';
    let hasProcFs = false;
    if (!isWin) {
      try { hasProcFs = fs.statSync('/proc/self').isDirectory(); } catch (_) {}
    }
    const osTag = isWin ? 'windows' : (hasProcFs ? 'linux' : (process.platform === 'darwin' ? 'darwin' : 'unix'));

    let pf = '', nf = '', backend = '', procText = '', netText = '', uidText = '', pw = '', nw = '';
    let truncated = false;

    if (hasProcFs) {
      backend = 'procfs';
      const res = collectLinuxProc(wantProc, wantNet);
      if (wantProc) { pf = 'lp'; procText = res.procText; }
      if (wantNet) { nf = 'ln'; netText = res.netText; }
      uidText = res.uidText;
      truncated = res.truncated;
    } else if (isWin) {
      backend = 'win-cmd';
      if (wantProc) {
        pf = 'wt';
        const r = execCmd('cmd.exe', ['/c', 'tasklist /FO CSV /NH'], timeoutMs);
        procText = r.out; pw = r.err;
      }
      if (wantNet) {
        nf = 'wn';
        const r = execCmd('cmd.exe', ['/c', 'netstat -ano'], timeoutMs);
        if (r.err) nw = r.err;
        else netText = r.out.split('\n').map((l) => l.trim()).filter((l) => l.startsWith('TCP') || l.startsWith('UDP')).join('\n') + '\n';
      }
    } else {
      backend = 'unix-cmd';
      if (wantProc) {
        pf = 'ps';
        const r = execCmd('/bin/sh', ['-c', 'ps -axww -o pid=,ppid=,rss=,user=,args='], timeoutMs);
        procText = r.out; pw = r.err;
      }
      if (wantNet) {
        nf = 'lf';
        const r = execCmd('/bin/sh', ['-c', 'lsof -nP -iTCP -iUDP -F pPnT'], timeoutMs, true);
        netText = r.out; nw = r.err;
      }
    }

    if ((wantProc && !procText && pw) && (!wantNet || (!netText && nw))) {
      return { ok: '0', error_code: 'collect_failed', error_message: pw || nw };
    }

    let pBuf = Buffer.from(procText, 'utf8');
    let nBuf = Buffer.from(netText, 'utf8');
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
      os: osTag,
      pf,
      nf,
      p: pBuf,
      n: nBuf,
      z: zFlag,
      b: backend,
      ms: String(Date.now() - t0),
    };
    if (uidText) out.u = uidText;
    if (truncated) out.tr = '1';
    if (pw) out.pw = pw;
    if (nw) out.nw = nw;
    return out;
  },
  close() {},
};
