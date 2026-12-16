'use strict';

const childProcess = require('child_process');
const zlib = require('zlib');

const DEF_TIMEOUT_MS = 8000;
const MAX_TIMEOUT_MS = 20000;
const MAX_CMD_BYTES = 1024 * 1024;

function argStr(args, key, fallback) {
  const val = args && args[key];
  if (val === undefined || val === null) return fallback;
  return Buffer.isBuffer(val) ? (val.length ? val.toString('utf8') : fallback) : String(val);
}

function argInt(args, key, fallback) {
  const val = args && args[key];
  if (typeof val === 'number' && Number.isFinite(val)) return val | 0;
  const parsed = parseInt(argStr(args, key, '').trim(), 10);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function execShell(cmd, timeoutMs, allowExitOneEmpty) {
  const res = childProcess.spawnSync('/bin/sh', ['-c', cmd], {
    timeout: timeoutMs,
    maxBuffer: MAX_CMD_BYTES * 2,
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

module.exports = {
  exec(args) {
    const startedAt = Date.now();
    let mode = argStr(args, 'm', 'all').trim().toLowerCase();
    if (mode !== 'proc' && mode !== 'net') mode = 'all';
    const timeoutMs = Math.max(1000, Math.min(MAX_TIMEOUT_MS, argInt(args, 't', DEF_TIMEOUT_MS)));
    const wantProc = mode !== 'net';
    const wantNet = mode !== 'proc';

    let pf = '';
    let nf = '';
    let procText = '';
    let netText = '';
    let pw = '';
    let nw = '';

    if (wantProc) {
      pf = 'ps';
      const res = execShell('ps -axww -o pid=,ppid=,rss=,user=,args=', timeoutMs);
      procText = res.out;
      pw = res.err;
    }
    if (wantNet) {
      nf = 'lf';
      const res = execShell('lsof -nP -iTCP -iUDP -F pPnT', timeoutMs, true);
      netText = res.out;
      nw = res.err;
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
      os: process.platform === 'darwin' ? 'darwin' : 'unix',
      pf,
      nf,
      p: pBuf,
      n: nBuf,
      z: zFlag,
      b: 'unix-cmd',
      ms: String(Date.now() - startedAt),
    };
    if (pw) out.pw = pw;
    if (nw) out.nw = nw;
    return out;
  },
  close() {},
};
