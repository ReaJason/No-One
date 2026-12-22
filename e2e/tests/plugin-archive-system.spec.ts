import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import Module from 'node:module';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT, startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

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

function verifyZip(zipPath: string, password: string): { names: string[]; content: string; encrypted: boolean } {
  const py = [
    'import zipfile,sys,json',
    'z=zipfile.ZipFile(sys.argv[1])',
    'names=z.namelist()',
    'zi=z.getinfo("a.txt")',
    'content=z.read("a.txt",pwd=sys.argv[2].encode()).decode()',
    'print(json.dumps({"names":names,"content":content,"encrypted":bool(zi.flag_bits & 1)}))',
  ].join('\n');
  const out = execFileSync('python3', ['-c', py, zipPath, password], { encoding: 'utf8' });
  const parsed = JSON.parse(out.trim()) as { names: string[]; content: string; encrypted: boolean };
  return parsed;
}

test.describe('Plugin schema, run logs and encrypted archive E2E', () => {
  let server: HeadlessServerHandle;
  let targetServer: http.Server;
  let activeMiddleware:
    | ((req: http.IncomingMessage, res: http.ServerResponse, next: () => void) => void)
    | null = null;
  let rootDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-plugin-archive-system-');
    targetServer = http.createServer((req, res) => {
      if (activeMiddleware) {
        activeMiddleware(req, res, () => {
          res.writeHead(404);
          res.end('not handled');
        });
        return;
      }
      res.writeHead(503);
      res.end('no middleware');
    });
    await new Promise<void>((resolve) => targetServer.listen(0, '127.0.0.1', () => resolve()));
    rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-archive-plugin-e2e-'));
    fs.mkdirSync(path.join(rootDir, 'dir', 'sub'), { recursive: true });
    fs.writeFileSync(path.join(rootDir, 'a.txt'), 'alpha payload for archive system\n');
    fs.writeFileSync(path.join(rootDir, 'dir', 'sub', 'b.bin'), Buffer.alloc(2048, 7));
  });

  test.afterEach(async () => {
    await new Promise<void>((resolve) => targetServer.close(() => resolve()));
    if (rootDir) fs.rmSync(rootDir, { recursive: true, force: true });
    if (server) await server.stop();
  });

  test('archive.pack is a schema-driven extension, emits live and persisted run logs, and creates password-protected multi-path archives', async ({
    page,
  }) => {
    const targetPort = (targetServer.address() as { port: number }).port;
    const endpoint = `http://127.0.0.1:${targetPort}/nnep`;

    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const preview = await previewPromise;
    expect(preview.ok()).toBeTruthy();
    activeMiddleware = loadNodeMiddleware((await preview.json()).script.content);

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('Archive System Node Target');
    await page.getByTestId('create-site-endpoint').fill(endpoint);
    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createdSiteId: string = (await (await createPromise).json()).site.id;

    await page.goto(`${server.baseURL}/sites/${createdSiteId}?tab=plugins`);
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('extension-plugin-archive.pack')).toBeVisible();
    await page.getByTestId('extension-plugin-archive.pack').click();
    await expect(page.getByTestId('plugin-form-archive.pack')).toBeVisible();

    // select / number / string / boolean controls are driven by args_schema.
    await expect(page.getByTestId('plugin-schema-input-action')).toHaveValue('compress');
    await expect(page.getByTestId('plugin-schema-field-paths')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-field-password')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-input-level')).toHaveAttribute('type', 'number');
    await expect(page.getByTestId('plugin-schema-input-level')).toHaveValue('6');
    await expect(page.getByTestId('plugin-schema-field-archive')).toHaveCount(0);

    // Changing the select switches the visible field set.
    await page.getByTestId('plugin-schema-input-action').selectOption('list');
    await expect(page.getByTestId('plugin-schema-field-paths')).toHaveCount(0);
    await expect(page.getByTestId('plugin-schema-field-password')).toHaveCount(0);
    await expect(page.getByTestId('plugin-schema-field-archive')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-field-page')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-field-page_size')).toBeVisible();
    await page.getByTestId('plugin-schema-input-action').selectOption('compress');

    // Client validation is local and reports the missing required textarea.
    await page.getByTestId('plugin-execute-btn').click();
    await expect(page.getByTestId('plugin-schema-errors')).toContainText('required');
    await expect(page.getByTestId('plugin-schema-errors')).toContainText('Source paths');

    const archivePath = path.join(rootDir, 'protected-bundle.zip');
    const password = 'p@ss-密码';
    await page.getByTestId('plugin-schema-input-paths').fill(`${rootDir}/a.txt\n${rootDir}/dir`);
    await page.getByTestId('plugin-schema-input-output').fill(archivePath);
    await page.getByTestId('plugin-schema-input-level').fill('9');
    await page.getByTestId('plugin-schema-input-password').fill(password);

    // Artificially delay the exec request once to observe the live running state.
    await page.route('**/api/sites/*/plugins/exec', async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 500));
      await route.continue();
    });
    await page.getByTestId('plugin-execute-btn').click();
    await expect(page.getByTestId('plugin-live-run-status')).toBeVisible({ timeout: 2000 });
    await expect(page.getByTestId('plugin-live-run-status')).toContainText('Running');

    await expect(page.getByTestId('plugin-exec-result-card')).toBeVisible({ timeout: 20_000 });
    await page.unroute('**/api/sites/*/plugins/exec');
    await expect(page.getByTestId('plugin-run-log-panel')).toBeVisible();
    await expect(page.getByTestId('plugin-run-log-status')).toHaveText('Success');
    await expect(page.getByTestId('plugin-run-log-entry')).toHaveCount(5);
    const logData = await page.getByTestId('plugin-run-log-data').allTextContents();
    expect(logData.join('\n')).toContain('"runtime": "nodejs"');
    expect(logData.join('\n')).toContain('"result"');
    expect(logData.join('\n')).toContain('archive.pack');

    // The encrypted archive is real ZipCrypto readable by Python's zipfile with the password.
    const zipCheck = verifyZip(archivePath, password);
    expect(zipCheck.encrypted).toBe(true);
    expect(zipCheck.content).toBe('alpha payload for archive system\n');
    expect(zipCheck.names).toContain('a.txt');
    expect(zipCheck.names).toContain('dir/sub/b.bin');

    // Plugins Workbench: switch to action=extract and verify password & overwrite fields decrypt the archive.
    const workbenchExtractDir = path.join(rootDir, 'workbench-extracted');
    await page.getByTestId('plugin-schema-input-action').selectOption('extract');
    await expect(page.getByTestId('plugin-schema-field-password')).toBeVisible();
    await expect(page.getByTestId('plugin-schema-field-overwrite')).toBeVisible();
    await page.getByTestId('plugin-schema-input-archive').fill(archivePath);
    await page.getByTestId('plugin-schema-input-output').fill(workbenchExtractDir);
    await page.getByTestId('plugin-schema-input-password').fill(password);
    await page.getByTestId('plugin-execute-btn').click();
    await expect(page.getByTestId('plugin-run-log-status')).toHaveText('Success', { timeout: 20_000 });
    expect(fs.readFileSync(path.join(workbenchExtractDir, 'a.txt'), 'utf8')).toBe(
      'alpha payload for archive system\n'
    );

    // The run log is also persisted in plugin action history and visible after reload.
    await page.reload();
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('extension-plugin-archive.pack').click();
    const historyEntry = page.getByTestId('plugins-history-entry').first();
    await expect(historyEntry).toBeVisible({ timeout: 15_000 });
    await historyEntry.getByTestId('plugins-history-toggle').click();
    await expect(page.getByTestId('plugins-history-details')).toContainText('Run Log');
    await expect(page.getByTestId('plugins-history-details').getByTestId('plugin-run-log-panel')).toBeVisible();

    // File Manager: select multiple files/folders, get local cycle preflight, password + level fields.
    await page.goto(`${server.baseURL}/sites/${createdSiteId}?tab=files`);
    await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('fs-path-input').fill(rootDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toContainText(path.basename(rootDir), {
      timeout: 15_000,
    });
    const resolvedRoot = ((await page.getByTestId('fs-resolved-path').textContent()) || rootDir).trim();
    await page.getByTestId('fs-select-a.txt').click();
    await page.getByTestId('fs-select-dir').click();
    await expect(page.getByTestId('fs-batch-bar')).toContainText('2 selected');
    await page.getByTestId('fs-batch-archive-btn').click();
    await expect(page.getByTestId('fs-archive-modal')).toBeVisible();

    // Output inside a selected directory is detected before submit as a possible self-inclusion loop.
    await page.getByTestId('fs-archive-output').fill(path.join(resolvedRoot, 'dir', 'inside.zip'));
    await expect(page.getByTestId('fs-archive-preflight-alert')).toBeVisible();
    await expect(page.getByTestId('fs-archive-preflight-alert')).toContainText('self-inclusion');
    await page.getByTestId('fs-archive-password').fill(password);
    await page.getByTestId('fs-archive-level').selectOption('9');
    await page.getByTestId('fs-archive-submit').click();
    await expect(page.getByTestId('fs-archive-modal')).toHaveCount(0, { timeout: 20_000 });
    expect(fs.existsSync(path.join(resolvedRoot, 'dir', 'inside.zip'))).toBe(true);

    const nestedCheck = verifyZip(path.join(resolvedRoot, 'dir', 'inside.zip'), password);
    expect(nestedCheck.encrypted).toBe(true);
    // The output file is excluded from the archive instead of recursively including itself.
    expect(nestedCheck.names).not.toContain(path.join('dir', 'inside.zip'));
    expect(nestedCheck.names).toContain('dir/sub/b.bin');

    // File Manager Archive Inspector: inspect encrypted archive, verify Encrypted badge, and extract with password.
    await page.getByTestId('fs-inspect-archive-protected-bundle.zip').click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('fs-archive-entry-encrypted').first()).toBeVisible({ timeout: 15_000 });
    const inspectorExtractDir = path.join(resolvedRoot, 'inspector-extracted');
    await page.getByTestId('fs-archive-extract-output').fill(inspectorExtractDir);
    await page.getByTestId('fs-archive-extract-password').fill(password);
    await page.getByTestId('fs-archive-extract-submit').click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toHaveCount(0, { timeout: 20_000 });
    expect(fs.readFileSync(path.join(inspectorExtractDir, 'a.txt'), 'utf8')).toBe(
      'alpha payload for archive system\n'
    );
  });
});
