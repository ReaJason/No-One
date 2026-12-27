import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';

const ROOT = path.resolve(__dirname, '../..');
const BIN = path.join(ROOT, 'bin', 'noone-desktop');
const FRONTEND_DIR = path.join(ROOT, 'frontend');
const VITE_BIN = path.join(FRONTEND_DIR, 'node_modules', 'vite', 'bin', 'vite.js');

async function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = http.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close();
        reject(new Error('failed to allocate port'));
        return;
      }
      const port = addr.port;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForHTTP(url: string, timeoutMs = 20_000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.status > 0) return;
    } catch {
      // retry until ready
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}`);
}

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

function stopChild(proc?: ChildProcess) {
  if (!proc || proc.killed) return;
  try {
    proc.kill('SIGTERM');
  } catch {
    // ignore cleanup error
  }
}

test.describe('Dev Browser Entry Workflow', () => {
  let tmpDir: string;
  let wsDir: string;
  let apiUrl: string;
  let viteUrl: string;
  let debugUrl: string;
  let debugToken: string;
  let desktopProc: ChildProcess;
  let viteProc: ChildProcess;

  test.beforeAll(async () => {
    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-dev-entry-e2e-'));
    wsDir = path.join(tmpDir, 'ws');
    fs.mkdirSync(wsDir, { recursive: true });

    const apiPort = await getFreePort();
    const vitePort = await getFreePort();
    apiUrl = `http://127.0.0.1:${apiPort}`;
    viteUrl = `http://127.0.0.1:${vitePort}`;

    let stdoutBuf = '';
    desktopProc = spawn(
      BIN,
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

    await waitForHTTP(`${apiUrl}/api/workspace`);
    const urlMatch = await waitForMatch(
      () => stdoutBuf,
      /NoOne Dev Browser URL:\s+(http:\/\/127\.0\.0\.1:\d+\/#noone-dev-token=([0-9a-f]+))/
    );
    debugUrl = urlMatch[1];
    debugToken = urlMatch[2];
    expect(stdoutBuf).toContain(`NoOne Dev Workspace: ${wsDir}`);

    const appLogPath = path.join(wsDir, 'logs', 'app.log');
    if (fs.existsSync(appLogPath)) {
      const logContent = fs.readFileSync(appLogPath, 'utf8');
      expect(logContent).not.toContain(debugToken);
    }

    let viteStderr = '';
    viteProc = spawn(
      process.execPath,
      [VITE_BIN, '--host', '127.0.0.1', '--port', String(vitePort), '--bypass-lock'],
      {
        cwd: FRONTEND_DIR,
        env: {
          ...process.env,
          NOONE_API_URL: apiUrl,
        },
        stdio: 'pipe',
      }
    );
    viteProc.stderr?.on('data', (chunk) => {
      viteStderr += chunk.toString('utf8');
    });
    try {
      await waitForHTTP(`${viteUrl}/`);
    } catch (err) {
      throw new Error(`${String(err)}\nvite stderr:\n${viteStderr}`, { cause: err });
    }
  });

  test.afterAll(() => {
    stopChild(viteProc);
    stopChild(desktopProc);
    try {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    } catch {
      // ignore temp cleanup errors
    }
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
    const nonDevApiPort = await getFreePort();
    const nonDevVitePort = await getFreePort();
    const nonDevApiUrl = `http://127.0.0.1:${nonDevApiPort}`;
    const nonDevViteUrl = `http://127.0.0.1:${nonDevVitePort}`;

    let nonDevDesktop: ChildProcess | undefined;
    let nonDevVite: ChildProcess | undefined;
    try {
      nonDevDesktop = spawn(
        BIN,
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
      await waitForHTTP(`${nonDevApiUrl}/api/workspace`);

      let nonDevViteStderr = '';
      nonDevVite = spawn(
        process.execPath,
        [VITE_BIN, '--host', '127.0.0.1', '--port', String(nonDevVitePort), '--bypass-lock'],
        {
          cwd: FRONTEND_DIR,
          env: { ...process.env, NOONE_API_URL: nonDevApiUrl },
          stdio: 'pipe',
        }
      );
      nonDevVite.stderr?.on('data', (chunk) => {
        nonDevViteStderr += chunk.toString('utf8');
      });
      try {
        await waitForHTTP(`${nonDevViteUrl}/`);
      } catch (err) {
        throw new Error(`${String(err)}\nvite stderr:\n${nonDevViteStderr}`, { cause: err });
      }

      await page.goto(nonDevViteUrl);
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
      stopChild(nonDevVite);
      stopChild(nonDevDesktop);
      try {
        fs.rmSync(nonDevDir, { recursive: true, force: true });
      } catch {
        // ignore cleanup error
      }
    }
  });
});
