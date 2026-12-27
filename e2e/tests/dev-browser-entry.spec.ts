import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  allocateFreePort,
  DESKTOP_BIN,
  ensureDesktopBinary,
  REPO_ROOT,
  stopChildProcess,
  waitForHTTPReady,
} from './helpers/server';

const FRONTEND_DIR = path.join(REPO_ROOT, 'frontend');
const VITE_BIN = path.join(FRONTEND_DIR, 'node_modules', 'vite', 'bin', 'vite.js');

const acceptAnyStatus = (status: number) => status > 0;

async function waitForMatch(
  getBuffer: () => string,
  pattern: RegExp,
  timeoutMs = 15_000
): Promise<RegExpMatchArray> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const match = getBuffer().match(pattern);
    if (match) return match;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`Timed out waiting for pattern ${pattern} in output:\n${getBuffer()}`);
}

async function startViteDevServer(
  vitePort: number,
  apiUrl: string
): Promise<{ proc: ChildProcess; url: string }> {
  const url = `http://127.0.0.1:${vitePort}`;
  let stderr = '';
  const proc = spawn(
    process.execPath,
    [VITE_BIN, '--host', '127.0.0.1', '--port', String(vitePort), '--bypass-lock'],
    {
      cwd: FRONTEND_DIR,
      env: { ...process.env, NOONE_API_URL: apiUrl },
      stdio: 'pipe',
    }
  );
  proc.stderr?.on('data', (chunk) => {
    stderr += chunk.toString('utf8');
  });
  try {
    await waitForHTTPReady(`${url}/`, 20_000, () => proc.exitCode !== null, acceptAnyStatus);
  } catch (err) {
    await stopChildProcess(proc);
    throw new Error(`${String(err)}\nvite stderr:\n${stderr}`, { cause: err });
  }
  return { proc, url };
}

test.describe('Dev Browser Entry Workflow', () => {
  let tmpDir: string;
  let wsDir: string;
  let apiUrl: string;
  let viteUrl: string;
  let debugUrl: string;
  let debugToken: string;
  let desktopProc: ChildProcess | null = null;
  let viteProc: ChildProcess | null = null;

  test.beforeAll(async () => {
    ensureDesktopBinary(DESKTOP_BIN);
    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-dev-entry-e2e-'));
    wsDir = path.join(tmpDir, 'ws');
    fs.mkdirSync(wsDir, { recursive: true });

    const apiPort = await allocateFreePort();
    const vitePort = await allocateFreePort();
    apiUrl = `http://127.0.0.1:${apiPort}`;
    viteUrl = `http://127.0.0.1:${vitePort}`;

    let stdoutBuf = '';
    desktopProc = spawn(
      DESKTOP_BIN,
      [
        '-headless',
        '-workspace',
        wsDir,
        '-http-addr',
        `127.0.0.1:${apiPort}`,
        '-mcp-auto-start=false',
        '-dev-url',
        viteUrl,
      ],
      { stdio: 'pipe' }
    );
    desktopProc.stdout?.on('data', (chunk) => {
      stdoutBuf += chunk.toString('utf8');
    });

    await waitForHTTPReady(
      `${apiUrl}/api/workspace`,
      20_000,
      () => desktopProc?.exitCode !== null,
      acceptAnyStatus
    );
    const urlMatch = await waitForMatch(
      () => stdoutBuf,
      /NoOne Dev Browser URL:\s+(http:\/\/127\.0\.0\.1:\d+\/#noone-dev-token=([0-9a-f]+))/
    );
    debugUrl = urlMatch[1];
    debugToken = urlMatch[2];
    expect(stdoutBuf).toContain(`NoOne Dev Workspace: ${wsDir}`);

    const appLogPath = path.join(wsDir, 'logs', 'app.log');
    if (fs.existsSync(appLogPath)) {
      expect(fs.readFileSync(appLogPath, 'utf8')).not.toContain(debugToken);
    }

    const vite = await startViteDevServer(vitePort, apiUrl);
    viteProc = vite.proc;
  });

  test.afterAll(async () => {
    await stopChildProcess(viteProc);
    await stopChildProcess(desktopProc);
    fs.rmSync(tmpDir, { recursive: true, force: true });
  });

  test('direct Vite visit displays API, workspace, and session status and enters dev browser session', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });

    await page.goto(viteUrl);

    await expect(page.getByTestId('session-token-guide')).toBeVisible();
    await expect(page.getByTestId('session-status-api-url')).toHaveText(apiUrl);
    await expect(page.getByTestId('session-status-workspace')).toHaveText(wsDir);
    await expect(page.getByTestId('session-status-state')).toContainText(
      /Dev mode ready|开发模式就绪/
    );
    await expect(page.getByTestId('enter-dev-session-btn')).toBeVisible();

    await page.getByTestId('enter-dev-session-btn').click();
    await expect(page.getByTestId('home-view')).toBeVisible();

    const footerSession = page.getByTestId('footer-session-status');
    await expect(footerSession).toBeVisible();
    await expect(footerSession).toHaveText(`DEV ${new URL(apiUrl).host}`);
    await footerSession.click();

    await expect(page.getByTestId('dev-session-popover')).toBeVisible();
    await expect(page.getByTestId('dev-popover-api-url')).toHaveText(apiUrl);
    await expect(page.getByTestId('dev-popover-workspace')).toHaveText(wsDir);
    await expect(page.getByTestId('dev-popover-session-state')).toContainText(
      /Dev browser session|开发浏览器临时会话/
    );

    await page.getByTestId('leave-dev-session-btn').click();
    await expect(page.getByTestId('session-token-guide')).toBeVisible();
    expect(consoleErrors).toEqual([]);
  });

  test('printed dev debug URL authenticates directly, strips hash token, and survives reload', async ({
    page,
  }) => {
    await page.goto(debugUrl);

    await expect(page.getByTestId('home-view')).toBeVisible();
    expect(page.url()).not.toContain('noone-dev-token');
    expect(page.url()).not.toContain(debugToken);

    await page.reload();
    await expect(page.getByTestId('home-view')).toBeVisible();
  });

  test('non-dev backend hides dev browser session entry and rejects POST /api/dev/session', async ({
    page,
  }) => {
    const nonDevDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-nondev-e2e-'));
    const nonDevWs = path.join(nonDevDir, 'ws');
    fs.mkdirSync(nonDevWs, { recursive: true });
    const nonDevApiPort = await allocateFreePort();
    const nonDevVitePort = await allocateFreePort();
    const nonDevApiUrl = `http://127.0.0.1:${nonDevApiPort}`;

    let nonDevDesktop: ChildProcess | null = null;
    let nonDevVite: ChildProcess | null = null;
    try {
      nonDevDesktop = spawn(
        DESKTOP_BIN,
        [
          '-headless',
          '-workspace',
          nonDevWs,
          '-http-addr',
          `127.0.0.1:${nonDevApiPort}`,
          '-mcp-auto-start=false',
        ],
        { stdio: 'pipe' }
      );
      await waitForHTTPReady(
        `${nonDevApiUrl}/api/workspace`,
        20_000,
        () => nonDevDesktop?.exitCode !== null,
        acceptAnyStatus
      );

      const vite = await startViteDevServer(nonDevVitePort, nonDevApiUrl);
      nonDevVite = vite.proc;

      await page.goto(vite.url);
      await expect(page.getByTestId('session-token-guide')).toBeVisible();
      await expect(page.getByTestId('session-status-api-url')).toHaveText(nonDevApiUrl);
      await expect(page.getByTestId('session-status-workspace')).toHaveText(nonDevWs);
      await expect(page.getByTestId('enter-dev-session-btn')).toHaveCount(0);

      const status = await page.evaluate(async () => {
        const res = await fetch('/api/dev/session', {
          method: 'POST',
          headers: { 'X-NoOne-Dev-Entry': '1' },
        });
        return res.status;
      });
      expect(status).toBe(401);
    } finally {
      await stopChildProcess(nonDevVite);
      await stopChildProcess(nonDevDesktop);
      fs.rmSync(nonDevDir, { recursive: true, force: true });
    }
  });
});
