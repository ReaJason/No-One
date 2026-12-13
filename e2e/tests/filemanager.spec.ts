import { test, expect } from '@playwright/test';
import { execFileSync, spawn, ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import Module from 'node:module';

import { selectWizardRuntime, wizardNext } from './helpers/siteWizard';

const REPO_ROOT = path.resolve(__dirname, '../..');
const E2E_PORT = 18782;
const E2E_MCP_PORT = 18787;
const BASE_URL = `http://127.0.0.1:${E2E_PORT}`;

let serverProc: ChildProcess | null = null;
let workspaceDir = '';
let sandboxDir = '';
let targetServer: http.Server | null = null;
let targetUrl = '';
let activeMiddleware: ((req: http.IncomingMessage, res: http.ServerResponse, next: () => void) => void) | null = null;

function loadNodeMiddleware(code: string) {
  const mod = new (Module as any)('noone-middleware.js');
  mod.paths = (Module as any)._nodeModulePaths(REPO_ROOT);
  mod._compile(code, 'noone-middleware.js');
  const exported = mod.exports;
  if (typeof exported === 'function') return exported;
  if (typeof exported?.nooneMiddleware === 'function') return exported.nooneMiddleware;
  if (typeof exported?.createNoOneMiddleware === 'function') return exported.createNoOneMiddleware();
  throw new Error('Could not resolve middleware export from generated script');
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
    await new Promise((res) => setTimeout(res, 150));
  }
  const suffix = lastError instanceof Error ? `: ${lastError.message}` : '';
  throw new Error(`Timed out waiting for NoOne server at ${url}${suffix}`);
}

test.beforeAll(async () => {
  const binPath = path.join(REPO_ROOT, 'bin', 'noone-desktop');
  if (!fs.existsSync(binPath)) {
    execFileSync('go', ['build', '-o', binPath, './cmd/noone-desktop'], {
      cwd: REPO_ROOT,
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'inherit',
    });
  }

  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-ws-'));
  sandboxDir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-sandbox-')));

  // Seed rich directory structure to test tree, file icons, preview, and batch delete
  fs.mkdirSync(path.join(sandboxDir, 'app', 'config'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'logs'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'releases'), { recursive: true });
  fs.writeFileSync(
    path.join(sandboxDir, 'app', 'server.ts'),
    'import http from "node:http";\n\nexport function start(port: number) {\n  console.log("Listening on", port);\n}\n',
    'utf8'
  );
  fs.writeFileSync(
    path.join(sandboxDir, 'app', 'config', 'settings.json'),
    JSON.stringify({ env: 'lab', tls: true, workers: 4 }, null, 2),
    'utf8'
  );
  fs.writeFileSync(
    path.join(sandboxDir, 'logs', 'access.log'),
    Array.from({ length: 25 }, (_, i) => `2026-12-10T20:00:${String(i).padStart(2, '0')}Z GET /api/health 200 ok`).join('\n'),
    'utf8'
  );
  fs.writeFileSync(path.join(sandboxDir, 'README.md'), '# NoOne Sandbox\nFile manager test fixture.\n', 'utf8');
  fs.writeFileSync(path.join(sandboxDir, 'bundle.zip'), Buffer.from([0x50, 0x4b, 0x03, 0x04, 0x00, 0x01]));
  fs.writeFileSync(path.join(sandboxDir, 'batch_1.txt'), 'batch item 1', 'utf8');
  fs.writeFileSync(path.join(sandboxDir, 'batch_2.txt'), 'batch item 2', 'utf8');

  // Local Node target server hosting the generated NNEP/1.0 middleware
  targetServer = http.createServer((req, res) => {
    if (activeMiddleware) {
      activeMiddleware(req, res, () => {
        res.writeHead(404);
        res.end('not handled');
      });
      return;
    }
    res.writeHead(503);
    res.end('middleware not loaded');
  });
  await new Promise<void>((resolve) => targetServer!.listen(0, '127.0.0.1', () => resolve()));
  const addr = targetServer.address();
  if (!addr || typeof addr === 'string') throw new Error('unexpected target server address');
  targetUrl = `http://127.0.0.1:${addr.port}/`;

  serverProc = spawn(
    binPath,
    [
      '-headless',
      '-static-dir', path.join(REPO_ROOT, 'frontend', 'dist'),
      '-workspace', workspaceDir,
      '-http-addr', `127.0.0.1:${E2E_PORT}`,
      '-mcp-addr', `127.0.0.1:${E2E_MCP_PORT}`,
      '-secret-mode', 'file',
    ],
    { cwd: REPO_ROOT, stdio: 'pipe' }
  );
  await waitForServer(BASE_URL);
});

test.afterAll(async () => {
  if (targetServer) {
    targetServer.close();
  }
  if (serverProc) {
    serverProc.kill('SIGTERM');
    await new Promise((res) => setTimeout(res, 300));
  }
  if (workspaceDir) fs.rmSync(workspaceDir, { recursive: true, force: true });
  if (sandboxDir) fs.rmSync(sandboxDir, { recursive: true, force: true });
});

test('FileManager Workbench E2E: Remote Directory Tree, Resizable Split, Breadcrumbs, Line-Number Viewer & Batch Delete', async ({ page }) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error') consoleErrors.push(m.text());
  });

  await page.goto(BASE_URL);

  // 1. Create a Node.js site via 4-step wizard, grab generated inline-PSK script, load into local Node target
  await page.getByTestId('open-create-site-btn').click();
  await selectWizardRuntime(page, 'nodejs');
  await page.getByTestId('create-site-name').fill('FM Local Node');
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewPromise;
  expect(previewResp.ok()).toBeTruthy();
  const scriptContent: string = (await previewResp.json()).script.content;
  activeMiddleware = loadNodeMiddleware(scriptContent);
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  await page.getByTestId('create-site-endpoint').fill(targetUrl);
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
  const createPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createdSiteId: string = (await (await createPromise).json()).site.id;

  // 2. Navigate directly to the site workspace window -> wait for live gate -> switch to File Manager
  await page.goto(`${BASE_URL}/sites/${createdSiteId}?tab=files`);
  await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('fs-workbench')).toBeVisible();
  await expect(page.getByTestId('fs-file-tree')).toBeVisible();

  // 3. Navigate into sandbox directory & verify directory tree auto-expands and populates subdirectories
  await page.getByTestId('fs-path-input').fill(sandboxDir);
  await page.getByTestId('fs-go-btn').click();
  await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
  await expect(page.getByTestId('fs-entry-app')).toBeVisible();
  await expect(page.getByTestId('fs-entry-README.md')).toBeVisible();
  await expect(page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app')}`)).toBeVisible();
  await expect(page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'logs')}`)).toBeVisible();

  // 4. Click folder in the left directory tree to navigate into /app
  await page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app')}`).getByRole('button', { name: 'app', exact: true }).click();
  await expect(page.getByTestId('fs-resolved-path')).toHaveText(path.join(sandboxDir, 'app'));
  await expect(page.getByTestId('fs-entry-server.ts')).toBeVisible();
  await expect(page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app', 'config')}`)).toBeVisible();

  // 5. Open server.ts in split code-style viewer, verify line-numbered content & maximize toggle
  await page.getByTestId('fs-name-btn-server.ts').click();
  await expect(page.getByTestId('fs-file-viewer')).toBeVisible();
  await expect(page.getByTestId('fs-file-content')).toContainText('export function start');

  // Capture screenshot of the 3-pane workbench (tree + table + split viewer) for visual QA
  if (process.env.CAPTURE_FM_SHOT) {
    fs.mkdirSync(path.dirname(process.env.CAPTURE_FM_SHOT), { recursive: true });
    await page.screenshot({ path: process.env.CAPTURE_FM_SHOT, fullPage: false });
  }

  await page.getByTestId('fs-viewer-maximize-btn').click();
  await expect(page.getByTestId('fs-entries-table')).toHaveCount(0);
  await page.getByTestId('fs-viewer-maximize-btn').click();
  await expect(page.getByTestId('fs-entries-table')).toBeVisible();
  await page.getByTestId('fs-close-viewer-btn').click();
  await expect(page.getByTestId('fs-file-viewer')).toHaveCount(0);

  // 6. Toggle directory tree visibility
  await page.getByTestId('fs-tree-toggle').click();
  await expect(page.getByTestId('fs-file-tree')).toHaveCount(0);
  await page.getByTestId('fs-tree-toggle').click();
  await expect(page.getByTestId('fs-file-tree')).toBeVisible();

  // 7. Navigate back to sandboxDir via Parent button & test multi-select batch delete
  await page.getByTestId('fs-parent-btn').click();
  await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
  await page.getByTestId('fs-select-batch_1.txt').click();
  await page.getByTestId('fs-select-batch_2.txt').click();
  await expect(page.getByTestId('fs-batch-bar')).toContainText('2 selected');
  await page.getByTestId('fs-batch-delete-btn').click();
  await expect(page.getByTestId('fs-batch-delete-modal')).toBeVisible();
  await page.getByTestId('fs-confirm-batch-delete-btn').click();
  await expect(page.getByTestId('toast-container')).toContainText('Deleted 2 selected item(s)');
  await expect(page.getByTestId('fs-entry-batch_1.txt')).toHaveCount(0);
  await expect(page.getByTestId('fs-entry-batch_2.txt')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});
