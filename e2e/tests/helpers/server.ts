import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

export const REPO_ROOT = path.resolve(__dirname, '../../..');
export const DESKTOP_BIN = path.join(REPO_ROOT, 'bin', 'noone-desktop');
export const FRONTEND_DIST_DIR = path.join(REPO_ROOT, 'frontend', 'dist');

export async function allocateFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close();
        reject(new Error('failed to allocate free loopback port'));
        return;
      }
      const { port } = addr;
      srv.close(() => resolve(port));
    });
    srv.on('error', reject);
  });
}

export async function waitForHTTPReady(url: string, timeoutMs = 15_000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.status > 0) return;
    } catch {
      // retry until ready
    }
    await new Promise((r) => setTimeout(r, 120));
  }
  throw new Error(`Timed out waiting for ${url}`);
}

export async function stopChildProcess(proc: ChildProcess | null, timeoutMs = 3_000): Promise<void> {
  if (!proc || proc.exitCode !== null) return;
  await new Promise<void>((resolve) => {
    const timer = setTimeout(() => {
      try {
        proc.kill('SIGKILL');
      } catch {
        // ignore
      }
      resolve();
    }, timeoutMs);
    proc.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    try {
      proc.kill('SIGTERM');
    } catch {
      clearTimeout(timer);
      resolve();
    }
  });
}

export interface HeadlessServerHandle {
  baseURL: string;
  mcpAddr: string;
  workspaceDir: string;
  proc: ChildProcess;
  stop: () => Promise<void>;
}

export interface StartHeadlessServerOptions {
  workspaceDir?: string;
  keepWorkspaceOnStop?: boolean;
}

export async function startHeadlessServer(
  prefix = 'noone-e2e-',
  options: StartHeadlessServerOptions = {}
): Promise<HeadlessServerHandle> {
  const ownsWorkspace = !options.workspaceDir;
  const workspaceDir = options.workspaceDir ?? fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const httpPort = await allocateFreePort();
  const mcpPort = await allocateFreePort();
  const baseURL = `http://127.0.0.1:${httpPort}`;
  const mcpAddr = `127.0.0.1:${mcpPort}`;

  const stderrChunks: string[] = [];
  const proc = spawn(
    DESKTOP_BIN,
    [
      '-headless',
      '-secret-mode',
      'file',
      '-workspace',
      workspaceDir,
      '-static-dir',
      FRONTEND_DIST_DIR,
      '-http-addr',
      `127.0.0.1:${httpPort}`,
      '-mcp-addr',
      mcpAddr,
    ],
    { stdio: 'pipe' }
  );
  proc.stderr?.on('data', (chunk) => stderrChunks.push(String(chunk)));

  try {
    await waitForHTTPReady(`${baseURL}/api/workspace`);
  } catch (err) {
    await stopChildProcess(proc);
    if (ownsWorkspace && !options.keepWorkspaceOnStop) {
      fs.rmSync(workspaceDir, { recursive: true, force: true });
    }
    throw new Error(`${String(err)}\nstderr:\n${stderrChunks.join('')}`);
  }

  return {
    baseURL,
    mcpAddr,
    workspaceDir,
    proc,
    stop: async () => {
      await stopChildProcess(proc);
      if (ownsWorkspace && !options.keepWorkspaceOnStop) {
        fs.rmSync(workspaceDir, { recursive: true, force: true });
      }
    },
  };
}
