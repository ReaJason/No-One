'use strict';

/**
 * NoOne Official Command Execution Plugin (cmd.exec v1.0.0) for Node.js 16 / 22+.
 * Zero external dependencies; uses built-in child_process, fs, and path only.
 */
const childProcess = require('child_process');
const fs = require('fs');
const path = require('path');

const DEFAULT_TIMEOUT_MS = 10000;
const MAX_TIMEOUT_MS = 25000;
const MAX_STDOUT_BYTES = 256 * 1024;
const MAX_STDERR_BYTES = 128 * 1024;

function argStr(args, key, def) {
  const v = args && args[key];
  if (!v || v.length === 0) return def;
  return Buffer.isBuffer(v) ? v.toString('utf8') : String(v);
}

function argInt(args, key, def) {
  const s = argStr(args, key, '').trim();
  if (!s) return def;
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function errOut(code, msg) {
  return { ok: '0', error_code: code, error_message: String(msg || code) };
}

function isStandaloneCd(cmd) {
  if (cmd === 'cd') return true;
  if (!cmd.startsWith('cd ')) return false;
  return !cmd.includes('&&') && !cmd.includes('||') && !cmd.includes(';') && !cmd.includes('|') && !cmd.includes('\n');
}

function extractCdTarget(cmd) {
  if (cmd.length <= 2) return '';
  let t = cmd.slice(2).trim();
  if (t.length >= 2 && ((t[0] === '"' && t[t.length - 1] === '"') || (t[0] === "'" && t[t.length - 1] === "'"))) {
    t = t.slice(1, -1);
  }
  return t;
}

module.exports = {
  exec(args) {
    const t0 = Date.now();
    const cmd = argStr(args, 'cmd', '').trim();
    if (!cmd) return errOut('invalid_command', 'command is required');

    const cwdArg = argStr(args, 'cwd', '').trim();
    const shell = argStr(args, 'shell', 'auto').trim().toLowerCase();
    let timeoutMs = argInt(args, 'timeout_ms', DEFAULT_TIMEOUT_MS);
    if (timeoutMs < 500) timeoutMs = 500;
    if (timeoutMs > MAX_TIMEOUT_MS) timeoutMs = MAX_TIMEOUT_MS;

    const cwd = path.resolve(cwdArg || process.cwd());
    try {
      if (!fs.statSync(cwd).isDirectory()) {
        return errOut('invalid_cwd', `not a directory: ${cwd}`);
      }
    } catch (_) {
      return errOut('invalid_cwd', `working directory does not exist: ${cwd}`);
    }

    if (isStandaloneCd(cmd)) {
      const target = extractCdTarget(cmd);
      let nextDir;
      if (!target || target === '~') {
        nextDir = process.env.HOME || process.env.USERPROFILE || cwd;
      } else {
        nextDir = path.resolve(cwd, target);
      }
      try {
        if (!fs.statSync(nextDir).isDirectory()) throw new Error('not dir');
        nextDir = fs.realpathSync(nextDir);
      } catch (_) {
        return {
          ok: '1', exit_code: '1', stdout: '',
          stderr: `cd: no such directory: ${target}\n`,
          cwd, backend: 'builtin-cd',
          duration_ms: String(Date.now() - t0), truncated: '0',
        };
      }
      return {
        ok: '1', exit_code: '0', stdout: '', stderr: '',
        cwd: nextDir, backend: 'builtin-cd',
        duration_ms: String(Date.now() - t0), truncated: '0',
      };
    }

    const isWin = process.platform === 'win32';
    let bin, binArgs;
    if (shell === 'powershell') {
      bin = 'powershell.exe';
      binArgs = ['-NoProfile', '-NonInteractive', '-Command', cmd];
    } else if (shell === 'cmd' || (shell === 'auto' && isWin)) {
      bin = 'cmd.exe';
      binArgs = ['/c', cmd];
    } else if (shell === 'bash') {
      bin = '/bin/bash';
      binArgs = ['-c', cmd];
    } else {
      bin = '/bin/sh';
      binArgs = ['-c', cmd];
    }

    const res = childProcess.spawnSync(bin, binArgs, {
      cwd,
      timeout: timeoutMs,
      maxBuffer: MAX_STDOUT_BYTES + MAX_STDERR_BYTES,
      windowsHide: true,
      encoding: 'buffer',
    });

    let truncated = false;
    let stdout = Buffer.isBuffer(res.stdout) ? res.stdout : Buffer.alloc(0);
    let stderr = Buffer.isBuffer(res.stderr) ? res.stderr : Buffer.alloc(0);
    if (stdout.length > MAX_STDOUT_BYTES) {
      stdout = stdout.subarray(0, MAX_STDOUT_BYTES);
      truncated = true;
    }
    if (stderr.length > MAX_STDERR_BYTES) {
      stderr = stderr.subarray(0, MAX_STDERR_BYTES);
      truncated = true;
    }

    const dur = String(Date.now() - t0);
    if (res.error) {
      if (res.error.code === 'ETIMEDOUT') {
        return {
          ok: '0', error_code: 'exec_timeout',
          error_message: `command exceeded timeout (${timeoutMs} ms)`,
          stdout, stderr, cwd, backend: 'child_process.spawnSync',
          duration_ms: dur, truncated: truncated ? '1' : '0',
        };
      }
      return errOut('exec_failed', res.error.message || String(res.error));
    }

    return {
      ok: '1',
      exit_code: String(typeof res.status === 'number' ? res.status : (res.signal ? 128 : 0)),
      stdout,
      stderr,
      cwd,
      backend: 'child_process.spawnSync',
      duration_ms: dur,
      truncated: truncated ? '1' : '0',
    };
  },
  close() {},
};
