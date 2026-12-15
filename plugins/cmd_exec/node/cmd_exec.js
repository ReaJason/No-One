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
  if (v === undefined || v === null) return def;
  return Buffer.isBuffer(v) ? (v.length ? v.toString('utf8') : def) : String(v);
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

async function stream(target, args, sink) {
  const cmd = argStr(args, 'cmd', '').trim();
  if (!cmd) throw new Error('command is required');
  const cwd = path.resolve(argStr(args, 'cwd', process.cwd()));
  if (!fs.statSync(cwd).isDirectory()) throw new Error('invalid working directory');
  const shell = argStr(args, 'shell', process.platform === 'win32' ? 'cmd' : 'sh').toLowerCase();
  let executable = '/bin/sh';
  let argv = ['-c', cmd];
  if (shell === 'bash') { executable = '/bin/bash'; }
  if (shell === 'cmd') { executable = 'cmd.exe'; argv = ['/c', cmd]; }
  if (shell === 'powershell') { executable = 'powershell.exe'; argv = ['-NoProfile', '-NonInteractive', '-Command', cmd]; }
  const useProcessGroup = process.platform !== 'win32';
  const child = childProcess.spawn(executable, argv, { cwd, windowsHide: true, detached: useProcessGroup });
  const timeout = Math.max(500, Math.min(MAX_TIMEOUT_MS, argInt(args, 'timeout_ms', DEFAULT_TIMEOUT_MS)));
  const killChild = () => {
    if (useProcessGroup && child.pid) {
      try { process.kill(-child.pid, 'SIGKILL'); } catch (_) {}
    }
    try { child.kill('SIGKILL'); } catch (_) {}
  };
  let exited = false;
  let stdinClosed = false;
  let notifyExit;
  const exitNotification = new Promise((resolve) => { notifyExit = resolve; });
  const closeStdin = () => {
    if (stdinClosed) return;
    stdinClosed = true;
    child.stdin.once('error', () => {});
    child.stdin.destroy();
  };
  const onExit = () => {
    if (!exited) {
      exited = true;
      notifyExit(null);
    }
    closeStdin();
  };
  child.once('exit', onExit);
  child.once('error', onExit);
  const timer = setTimeout(() => { killChild(); }, timeout);
  timer.unref();
  sink.onAbort = () => { closeStdin(); killChild(); };
  let writing = Promise.resolve();
  const output = (chunk) => {
    writing = writing.then(() => sink.write(chunk));
    writing.catch(() => killChild());
  };
  child.stdout.on('data', output);
  child.stderr.on('data', output);
  const input = (async () => {
    while (!exited && !stdinClosed && !child.stdin.destroyed) {
      const chunk = await Promise.race([sink.read(64 * 1024), exitNotification]);
      if (chunk === null || !chunk.length) break;
      const writable = child.stdin.write(chunk);
      if (!writable) {
        await new Promise((resolve) => {
          const cleanup = () => {
            child.stdin.removeListener('drain', onDrain);
            child.stdin.removeListener('close', onClose);
            child.stdin.removeListener('error', onClose);
          };
          const onDrain = () => { cleanup(); resolve(); };
          const onClose = () => { cleanup(); resolve(); };
          child.stdin.once('drain', onDrain);
          child.stdin.once('close', onClose);
          child.stdin.once('error', onClose);
        });
      }
    }
    if (!exited && !stdinClosed && !child.stdin.destroyed) child.stdin.end();
  })();
  try {
    const code = await new Promise((resolve, reject) => {
      child.once('error', reject);
      child.once('close', resolve);
    });
    await input;
    await writing;
    await sink.end();
    return { exit_code: code === null ? -1 : code };
  } finally {
    clearTimeout(timer);
    sink.onAbort = null;
    killChild();
  }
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
  stream,
  close() {},
};
