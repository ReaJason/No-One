'use strict';

const childProcess = require('child_process');
const fs = require('fs');
const path = require('path');

const DEFAULT_TIMEOUT_MS = 10000;
const MAX_TIMEOUT_MS = 25000;
const MAX_STDOUT_BYTES = 256 * 1024;
const MAX_STDERR_BYTES = 128 * 1024;

function argStr(args, key, fallback) {
  const val = args && args[key];
  if (val === undefined || val === null) return fallback;
  return Buffer.isBuffer(val) ? (val.length ? val.toString('utf8') : fallback) : String(val);
}

function argInt(args, key, fallback) {
  const parsed = parseInt(argStr(args, key, '').trim(), 10);
  return Number.isFinite(parsed) ? parsed : fallback;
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
  let target = cmd.slice(2).trim();
  if (target.length >= 2 && ((target[0] === '"' && target[target.length - 1] === '"') || (target[0] === "'" && target[target.length - 1] === "'"))) {
    target = target.slice(1, -1);
  }
  return target;
}

function resolveWinShell(shellName, cmd) {
  if (shellName === 'powershell') {
    return ['powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', cmd]];
  }
  return ['cmd.exe', ['/c', cmd]];
}

async function stream(_target, args, sink) {
  const cmd = argStr(args, 'cmd', '').trim();
  if (!cmd) throw new Error('command is required');
  const cwd = path.resolve(argStr(args, 'cwd', process.cwd()));
  if (!fs.statSync(cwd).isDirectory()) throw new Error('invalid working directory');

  const [executable, argv] = resolveWinShell(argStr(args, 'shell', 'cmd').toLowerCase(), cmd);
  const child = childProcess.spawn(executable, argv, { cwd, windowsHide: true });
  const timeout = Math.max(500, Math.min(MAX_TIMEOUT_MS, argInt(args, 'timeout_ms', DEFAULT_TIMEOUT_MS)));

  let killed = false;
  const killChild = () => {
    if (killed) return;
    killed = true;
    if (child.pid) {
      try {
        childProcess.spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { windowsHide: true });
      } catch (_) {}
    }
    try { child.kill(); } catch (_) {}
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

  const timer = setTimeout(killChild, timeout);
  timer.unref();
  sink.onAbort = () => { closeStdin(); killChild(); };

  let writing = Promise.resolve();
  const forwardOutput = (chunk) => {
    writing = writing.then(() => sink.write(chunk));
    writing.catch(killChild);
  };
  child.stdout.on('data', forwardOutput);
  child.stderr.on('data', forwardOutput);

  const inputPump = (async () => {
    while (!exited && !stdinClosed && !child.stdin.destroyed) {
      const chunk = await Promise.race([sink.read(64 * 1024), exitNotification]);
      if (chunk === null || !chunk.length) break;
      if (!child.stdin.write(chunk)) {
        await new Promise((resolve) => {
          const done = () => {
            child.stdin.removeListener('drain', done);
            child.stdin.removeListener('close', done);
            child.stdin.removeListener('error', done);
            resolve();
          };
          child.stdin.once('drain', done);
          child.stdin.once('close', done);
          child.stdin.once('error', done);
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
    await inputPump;
    await writing;
    await sink.end();
    return { exit_code: code === null ? -1 : code };
  } finally {
    clearTimeout(timer);
    sink.onAbort = null;
    if (!exited) killChild();
  }
}

module.exports = {
  exec(args) {
    const startedAt = Date.now();
    const cmd = argStr(args, 'cmd', '').trim();
    if (!cmd) return errOut('invalid_command', 'command is required');

    const shell = argStr(args, 'shell', 'auto').trim().toLowerCase();
    const timeoutMs = Math.max(500, Math.min(MAX_TIMEOUT_MS, argInt(args, 'timeout_ms', DEFAULT_TIMEOUT_MS)));
    const cwd = path.resolve(argStr(args, 'cwd', '').trim() || process.cwd());

    try {
      if (!fs.statSync(cwd).isDirectory()) return errOut('invalid_cwd', `not a directory: ${cwd}`);
    } catch (_) {
      return errOut('invalid_cwd', `working directory does not exist: ${cwd}`);
    }

    if (isStandaloneCd(cmd)) {
      const target = extractCdTarget(cmd);
      let nextDir = (!target || target === '~') ? (process.env.USERPROFILE || cwd) : path.resolve(cwd, target);
      try {
        if (!fs.statSync(nextDir).isDirectory()) throw new Error('not dir');
        nextDir = fs.realpathSync(nextDir);
      } catch (_) {
        return {
          ok: '1', exit_code: '1', stdout: '',
          stderr: `cd: no such directory: ${target}\n`,
          cwd, backend: 'builtin-cd',
          duration_ms: String(Date.now() - startedAt), truncated: '0',
        };
      }
      return {
        ok: '1', exit_code: '0', stdout: '', stderr: '',
        cwd: nextDir, backend: 'builtin-cd',
        duration_ms: String(Date.now() - startedAt), truncated: '0',
      };
    }

    const [bin, binArgs] = resolveWinShell(shell, cmd);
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

    const durationMs = String(Date.now() - startedAt);
    if (res.error) {
      if (res.error.code === 'ETIMEDOUT') {
        return {
          ok: '0', error_code: 'exec_timeout',
          error_message: `command exceeded timeout (${timeoutMs} ms)`,
          stdout, stderr, cwd, backend: 'child_process.spawnSync',
          duration_ms: durationMs, truncated: truncated ? '1' : '0',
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
      duration_ms: durationMs,
      truncated: truncated ? '1' : '0',
    };
  },
  stream,
  close() {},
};
