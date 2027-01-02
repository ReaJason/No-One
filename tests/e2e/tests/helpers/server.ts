import type { Page } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

export const REPO_ROOT = path.resolve(__dirname, '../../../..');
export const DESKTOP_BIN = path.join(REPO_ROOT, 'build', 'bin', 'noone-desktop');
export const FRONTEND_DIST_DIR = path.join(REPO_ROOT, 'frontend', 'dist');

export function ensureDesktopBinary(binPath = DESKTOP_BIN): void {
  if (fs.existsSync(binPath)) return;
  execFileSync('go', ['build', '-o', binPath, './cmd/noone-desktop'], {
    cwd: REPO_ROOT,
    env: { ...process.env, CGO_ENABLED: '0' },
    stdio: 'inherit',
  });
}

export async function allocateFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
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

export async function flushBrowserTasks(page: Page): Promise<void> {
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        requestAnimationFrame(() => {
          requestAnimationFrame(() => {
            setTimeout(resolve, 0);
          });
        });
      })
  );
}

export async function waitForHTTPReady(
  url: string,
  timeoutMs = 15_000,
  isAborted?: () => boolean,
  acceptStatus?: (status: number) => boolean
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  const isAccepted = acceptStatus ?? ((status: number) => status >= 200 && status < 300);
  let lastError: unknown;
  while (Date.now() < deadline) {
    if (isAborted?.()) {
      throw new Error(`Process exited before ${url} became ready`);
    }
    try {
      const res = await fetch(url);
      if (isAccepted(res.status)) return;
      lastError = new Error(`HTTP ${res.status}`);
    } catch (err) {
      lastError = err;
    }
    await new Promise((r) => setTimeout(r, 120));
  }
  const suffix = lastError instanceof Error ? `: ${lastError.message}` : '';
  throw new Error(`Timed out waiting for ${url}${suffix}`);
}

export async function stopChildProcess(
  proc: ChildProcess | null,
  timeoutMs = 3_000
): Promise<void> {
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
  /**
   * Dedicated OPSEC tests keep the default-on workspace setting. Other specs
   * opt out after boot because command execution is intercepted by default.
   */
  keepOpsecEnabled?: boolean;
  env?: Record<string, string | undefined>;
  binPath?: string;
}

export interface JsonResponse<T = Record<string, unknown>> {
  status: number;
  ok: boolean;
  data: T;
}

export interface SessionClient {
  token: string;
  raw: (method: string, route: string, body?: unknown) => Promise<Response>;
  json: <T = Record<string, unknown>>(
    method: string,
    route: string,
    body?: unknown
  ) => Promise<JsonResponse<T>>;
}

export async function fetchSessionToken(baseURL: string): Promise<string> {
  const html = await (await fetch(baseURL)).text();
  const token = html.match(/name="noone-token" content="([^"]+)"/)?.[1];
  if (!token) throw new Error('headless server did not expose a session token');
  return token;
}

export async function createSessionClient(baseURL: string): Promise<SessionClient> {
  const token = await fetchSessionToken(baseURL);

  async function raw(method: string, route: string, body?: unknown): Promise<Response> {
    const headers: Record<string, string> = {
      'X-NoOne-Token': token,
    };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    return fetch(`${baseURL}${route}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  }

  async function json<T = Record<string, unknown>>(
    method: string,
    route: string,
    body?: unknown
  ): Promise<JsonResponse<T>> {
    const res = await raw(method, route, body);
    const text = await res.text();
    const data = (text ? JSON.parse(text) : {}) as T;
    return { status: res.status, ok: res.ok, data };
  }

  return { token, raw, json };
}

export async function setOpsecEnabledForTest(baseURL: string, enabled: boolean): Promise<void> {
  const token = await fetchSessionToken(baseURL);
  const res = await fetch(`${baseURL}/api/opsec`, {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      'X-NoOne-Token': token,
    },
    body: JSON.stringify({ enabled }),
  });
  if (!res.ok) {
    throw new Error(
      `set OPSEC enabled=${enabled} failed with HTTP ${res.status}: ${await res.text()}`
    );
  }
}

function buildChildEnv(overrides?: Record<string, string | undefined>): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...process.env };
  if (!overrides) return env;
  for (const [key, value] of Object.entries(overrides)) {
    if (value === undefined) {
      delete env[key];
    } else {
      env[key] = value;
    }
  }
  return env;
}

export async function startHeadlessServer(
  prefix = 'noone-e2e-',
  options: StartHeadlessServerOptions = {}
): Promise<HeadlessServerHandle> {
  const binPath = options.binPath ?? DESKTOP_BIN;
  ensureDesktopBinary(binPath);
  const ownsWorkspace = !options.workspaceDir;
  const workspaceDir = options.workspaceDir ?? fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const httpPort = await allocateFreePort();
  const mcpPort = await allocateFreePort();
  const baseURL = `http://127.0.0.1:${httpPort}`;
  const mcpAddr = `127.0.0.1:${mcpPort}`;

  const stderrChunks: string[] = [];
  const proc = spawn(
    binPath,
    [
      '-headless',
      '-workspace',
      workspaceDir,
      '-static-dir',
      FRONTEND_DIST_DIR,
      '-http-addr',
      `127.0.0.1:${httpPort}`,
      '-mcp-addr',
      mcpAddr,
    ],
    { cwd: REPO_ROOT, env: buildChildEnv(options.env), stdio: 'pipe' }
  );
  proc.stderr?.on('data', (chunk) => stderrChunks.push(String(chunk)));

  try {
    await waitForHTTPReady(`${baseURL}/api/workspace`, 15_000, () => proc.exitCode !== null);
    if (options.keepOpsecEnabled !== true) {
      await setOpsecEnabledForTest(baseURL, false);
    }
  } catch (err) {
    await stopChildProcess(proc);
    if (ownsWorkspace && !options.keepWorkspaceOnStop) {
      fs.rmSync(workspaceDir, { recursive: true, force: true });
    }
    throw new Error(`${String(err)}\nstderr:\n${stderrChunks.join('')}`, { cause: err });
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
