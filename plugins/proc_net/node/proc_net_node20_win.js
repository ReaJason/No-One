'use strict';

const childProcess = require('child_process');
const zlib = require('zlib');

const DEF_TIMEOUT_MS = 8000;
const MAX_TIMEOUT_MS = 20000;
const MAX_CMD_BYTES = 256 * 1024;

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

function execWinCmd(cmd, timeoutMs) {
  const res = childProcess.spawnSync('cmd.exe', ['/c', cmd], {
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
      pf = 'wt';
      const res = execWinCmd('tasklist /FO CSV /NH', timeoutMs);
      procText = res.out;
      pw = res.err;
    }
    if (wantNet) {
      nf = 'wn';
      const res = execWinCmd('netstat -ano', timeoutMs);
      if (res.err) {
        nw = res.err;
      } else {
        const lines = res.out.split('\n').map((l) => l.trim()).filter((l) => l.startsWith('TCP') || l.startsWith('UDP'));
        netText = lines.length ? lines.join('\n') + '\n' : '';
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
      os: 'windows',
      pf,
      nf,
      p: pBuf,
      n: nBuf,
      z: zFlag,
      b: 'win-cmd',
      ms: String(Date.now() - startedAt),
    };
    if (pw) out.pw = pw;
    if (nw) out.nw = nw;
    return out;
  },
  close() {},
};
