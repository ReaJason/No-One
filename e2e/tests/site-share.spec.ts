import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

import {
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

const REPO_ROOT = path.resolve(__dirname, '../..');

interface HeadlessInstance {
  proc: ChildProcess;
  workspaceDir: string;
  baseURL: string;
}

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close();
        reject(new Error('failed to allocate free port'));
        return;
      }
      const { port } = addr;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForServer(url: string, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  let lastError: unknown;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/api/workspace`);
      if (r.ok) return;
    } catch (err) {
      lastError = err;
    }
    await new Promise((res) => setTimeout(res, 120));
  }
  const suffix = lastError instanceof Error ? `: ${lastError.message}` : '';
  throw new Error(`Timed out waiting for NoOne server at ${url}${suffix}`);
}

async function startHeadlessWorkspace(binPath: string, prefix: string): Promise<HeadlessInstance> {
  const workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const port = await getFreePort();
  const mcpPort = await getFreePort();
  const baseURL = `http://127.0.0.1:${port}`;

  const proc = spawn(
    binPath,
    [
      '-headless',
      '-workspace',
      workspaceDir,
      '-http-addr',
      `127.0.0.1:${port}`,
      '-mcp-addr',
      `127.0.0.1:${mcpPort}`,
      '-static-dir',
      path.join(REPO_ROOT, 'frontend', 'dist'),
    ],
    {
      cwd: REPO_ROOT,
      env: { ...process.env, NOONE_LOG_STDERR: '0' },
      stdio: 'pipe',
    }
  );

  await waitForServer(baseURL);
  return { proc, workspaceDir, baseURL };
}

async function stopHeadlessWorkspace(inst: HeadlessInstance | null) {
  if (!inst) return;
  await new Promise<void>((resolve) => {
    const timer = setTimeout(resolve, 2000);
    inst.proc.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
    inst.proc.kill('SIGTERM');
  });
  fs.rmSync(inst.workspaceDir, { recursive: true, force: true });
}

async function installClipboardSpy(ctx: BrowserContext) {
  await ctx.addInitScript(() => {
    const state = { lastCopied: '' };
    (window as unknown as { __copiedSpy: typeof state }).__copiedSpy = state;
    const origClipboard = navigator.clipboard;
    const writeText = async (text: string) => {
      state.lastCopied = text;
      if (origClipboard?.writeText) {
        try {
          await origClipboard.writeText(text);
        } catch {
          // Headless WebKit rejects OS clipboard writes without native window focus
        }
      }
    };
    const readText = async () => state.lastCopied;
    try {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText, readText },
      });
    } catch {
      if (origClipboard) {
        origClipboard.writeText = writeText;
        origClipboard.readText = readText;
      }
    }
  });
}

async function readCopiedText(page: Page): Promise<string> {
  return page.evaluate(
    () =>
      (window as unknown as { __copiedSpy?: { lastCopied: string } }).__copiedSpy?.lastCopied || ''
  );
}

let wsA: HeadlessInstance | null = null;
let wsB: HeadlessInstance | null = null;
let nodeProc: ChildProcess | null = null;
let nodeTmpDir = '';

test.beforeAll(async () => {
  const binPath = path.join(REPO_ROOT, 'bin', 'noone-desktop');
  if (!fs.existsSync(binPath)) {
    execFileSync('go', ['build', '-o', binPath, './cmd/noone-desktop'], {
      cwd: REPO_ROOT,
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'inherit',
    });
  }
  [wsA, wsB] = await Promise.all([
    startHeadlessWorkspace(binPath, 'noone-share-wsA-'),
    startHeadlessWorkspace(binPath, 'noone-share-wsB-'),
  ]);
  nodeTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-share-node-'));
});

test.afterAll(async () => {
  if (nodeProc) {
    nodeProc.kill('SIGTERM');
    nodeProc = null;
  }
  if (nodeTmpDir) {
    fs.rmSync(nodeTmpDir, { recursive: true, force: true });
  }
  await Promise.all([stopHeadlessWorkspace(wsA), stopHeadlessWorkspace(wsB)]);
});

test('Team member shares live site link from Workspace A and teammate imports & connects in Workspace B', async ({
  browser,
  browserName,
}) => {
  if (!wsA || !wsB) throw new Error('workspaces not initialized');

  const ctxA = await browser.newContext();
  const ctxB = await browser.newContext();
  if (browserName === 'chromium') {
    await ctxA.grantPermissions(['clipboard-read', 'clipboard-write']);
    await ctxB.grantPermissions(['clipboard-read', 'clipboard-write']);
  }

  await installClipboardSpy(ctxA);
  await installClipboardSpy(ctxB);
  const pageA = await ctxA.newPage();
  const pageB = await ctxB.newPage();

  const errorsA: string[] = [];
  const errorsB: string[] = [];
  pageA.on('pageerror', (e) => errorsA.push(e.message));
  pageB.on('pageerror', (e) => errorsB.push(e.message));

  try {
    // 1. Member A generates a real Node.js NNEP/3.0 middleware in Workspace A and deploys it locally.
    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageA.getByTestId('open-import-site-btn')).toBeVisible();

    await openGenerator(pageA);
    await selectWizardRuntime(pageA, 'nodejs');

    const previewResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('builtin-generate-btn').click();
    const previewRes = await previewResPromise;
    expect(previewRes.ok()).toBeTruthy();
    const previewBody = (await previewRes.json()) as { script: { content: string } };

    const mwPath = path.join(nodeTmpDir, 'noone-middleware.js');
    fs.writeFileSync(mwPath, previewBody.script.content, 'utf8');

    const nodePort = await getFreePort();
    const nodeEndpoint = `http://127.0.0.1:${nodePort}/`;
    const srvPath = path.join(nodeTmpDir, 'server.js');
    fs.writeFileSync(
      srvPath,
      `const http = require('node:http');
const mw = require(${JSON.stringify(mwPath)});
http.createServer((req, res) => mw(req, res, () => {
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');
})).listen(${nodePort}, '127.0.0.1');`,
      'utf8'
    );

    nodeProc = spawn(process.execPath, [srvPath], { stdio: 'pipe' });
    await expect
      .poll(async () => {
        try {
          const r = await fetch(nodeEndpoint);
          return r.status;
        } catch {
          return 0;
        }
      })
      .toBe(200);

    // 2. Member A pairs the live Node.js endpoint with a loopback proxy (to test proxy handling).
    await pageA.getByTestId('generator-pair-site-btn').click();
    await expect(pageA.getByTestId('create-site-modal')).toBeVisible();

    await pageA.getByTestId('create-site-endpoint').fill(nodeEndpoint);
    await pageA.getByTestId('create-site-name').fill('Shared-Node-Prod');
    await ensureAdvancedOptionsExpanded(pageA);
    await pageA.getByTestId('create-site-proxy').fill('http://127.0.0.1:19999');

    const createResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('create-site-submit').click();
    const createRes = await createResPromise;
    expect(createRes.ok()).toBeTruthy();
    const createdSite = ((await createRes.json()) as { site: { id: string } }).site;

    // Navigate Member A back to Home fleet table and copy share link from row actions menu.
    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId(`site-row-${createdSite.id}`)).toBeVisible();
    await pageA.getByTestId(`site-actions-menu-${createdSite.id}`).click();
    await pageA.getByTestId(`share-site-${createdSite.id}`).click();

    await expect.poll(() => readCopiedText(pageA)).toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    const linkWithLoopbackProxy = await readCopiedText(pageA);

    // Also verify the inline toast action "Copy without proxy" strips the proxy cleanly.
    await expect(pageA.getByTestId('toast-copy-share-without-proxy-btn')).toBeVisible();
    await pageA.getByTestId('toast-copy-share-without-proxy-btn').click();
    await expect
      .poll(async () => {
        const current = await readCopiedText(pageA);
        return current !== linkWithLoopbackProxy && current.startsWith('noone://site/v1/');
      })
      .toBe(true);
    const linkWithoutProxy = await readCopiedText(pageA);

    // 3. Member B opens completely separate Workspace B (empty onboarding state) and switches from CreateSiteModal to ImportSiteModal!
    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageB.getByTestId('open-import-site-btn')).toBeVisible();
    await pageB.getByTestId('open-create-site-btn').click();
    await expect(pageB.getByTestId('create-site-modal')).toBeVisible();
    await pageB.getByTestId('create-site-switch-import-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    // Paste chat text containing the link WITH loopback proxy to verify loopback proxy detection & clearing.
    await pageB
      .getByTestId('import-site-textarea')
      .fill(`Hey teammate, hop onto this node:\n${linkWithLoopbackProxy}\nLet me know when done!`);

    await expect(pageB.getByTestId('import-preview-item-0')).toBeVisible();
    await expect(pageB.getByTestId('import-preview-item-0')).toContainText('Shared-Node-Prod');
    await expect(pageB.getByTestId('import-site-proxy-mode')).toBeVisible();

    // Clear the sender's unreachable loopback proxy and rename for Member B's view, then click "Import & Enter"!
    await pageB.getByTestId('import-site-proxy-mode').selectOption('clear');
    await pageB.getByTestId('import-site-name-input').fill('Imported-Node-Prod');

    const popupPromise = pageB.waitForEvent('popup');
    await pageB.getByTestId('import-site-submit-enter-btn').click();
    const workspacePageB = await popupPromise;
    workspacePageB.on('pageerror', (e) => errorsB.push(e.message));

    // Member B lands directly inside the live SiteWorkspaceWindow popup and completes a real NNEP/3.0 connection + snapshot!
    await expect(workspacePageB).toHaveURL(/\/sites\/site_/);
    await expect(workspacePageB.getByTestId('site-connection-trigger')).toBeVisible();
    await expect(workspacePageB.getByTestId('collect-snapshot-btn')).toBeVisible({
      timeout: 15_000,
    });
    await expect(workspacePageB.getByTestId('snapshot-detail-panel')).toBeVisible({
      timeout: 15_000,
    });

    // Member B can also share the site directly from inside the SiteWorkspaceWindow ConnectionInspectorPopover!
    await workspacePageB.getByTestId('site-connection-trigger').click();
    await expect(workspacePageB.getByTestId('site-connection-popover')).toBeVisible();
    await workspacePageB.getByTestId('workspace-share-site-btn').click();
    await expect
      .poll(() => readCopiedText(workspacePageB))
      .toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    await workspacePageB.close();

    // 4. Member B returns to Workspace B home, opens Import Link again, and tests conflict detection & update_existing.
    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('sites-table')).toContainText('Imported-Node-Prod');
    await pageB.getByTestId('open-import-site-btn').first().click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    await pageB.getByTestId('import-site-textarea').fill(linkWithoutProxy);
    await expect(pageB.getByTestId('import-conflict-badge-0')).toBeVisible();
    await expect(pageB.getByTestId('import-site-conflict-policy')).toHaveValue('update_existing');

    await pageB.getByTestId('import-site-submit-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeHidden();

    // Still 1 site row (updated in-place without duplicate creation), now named Shared-Node-Prod.
    await expect(pageB.locator('[data-testid^="site-row-"]')).toHaveCount(1);
    await expect(pageB.getByTestId('sites-table')).toContainText('Shared-Node-Prod');

    expect(errorsA).toEqual([]);
    expect(errorsB).toEqual([]);
  } finally {
    await ctxA.close();
    await ctxB.close();
  }
});
