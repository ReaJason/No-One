import { test, expect, type Page } from '@playwright/test';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { assertVisibleBadgesUnclipped } from './helpers/badgeAssertions';
import { startInProcessNodeTarget, type InProcessNodeTarget } from './helpers/nodeMiddleware';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
  type SessionClient,
} from './helpers/server';
import { attachConsoleErrorCollector } from './helpers/siteWizard';
import { buildStoredZip } from './helpers/zipBuilder';

test.describe('FileManager Workbench E2E', () => {
  test.describe.configure({ mode: 'serial' });

  let server: HeadlessServerHandle | null = null;
  let client: SessionClient | null = null;
  let baseURL = '';
  let sandboxDir = '';
  let createdSiteId = '';
  let nodeTarget: InProcessNodeTarget | null = null;
  let targetDelayMs = 0;
  let targetFailAfterPassCount = -1;
  let targetPassedCount = 0;
  let targetUploadChunkRequestCount = 0;

  async function openSandboxFiles(page: Page) {
    await page.goto(`${baseURL}/sites/${createdSiteId}?tab=files`);
    await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('fs-workbench')).toBeVisible();
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir, { timeout: 15_000 });
  }

  test.beforeAll(async () => {
    sandboxDir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-sandbox-')));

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
      Array.from(
        { length: 25 },
        (_, i) => `2026-12-10T20:00:${String(i).padStart(2, '0')}Z GET /api/health 200 ok`
      ).join('\n'),
      'utf8'
    );
    const largePad = 'x'.repeat(300);
    fs.writeFileSync(
      path.join(sandboxDir, 'logs', 'large_paged.log'),
      Array.from({ length: 650 }, (_, i) => {
        const num = String(i + 1).padStart(4, '0');
        return `LINE=${num} 2026-12-14T00:00:00Z payload=${largePad} END=${num}`;
      }).join('\n') + '\n',
      'utf8'
    );
    const largeBin = Buffer.alloc(150 * 1024, 0x00);
    Buffer.from([0x7f, 0x45, 0x4c, 0x46, 0x00, 0x01]).copy(largeBin, 0);
    Buffer.from('CHUNK0MK').copy(largeBin, 16);
    Buffer.from('CHUNK1MK').copy(largeBin, 65536 + 16);
    Buffer.from('CHUNK2MK').copy(largeBin, 131072 + 16);
    fs.writeFileSync(path.join(sandboxDir, 'releases', 'large_blob.bin'), largeBin);
    fs.writeFileSync(
      path.join(sandboxDir, 'README.md'),
      '# NoOne Sandbox\nFile manager test fixture.\n',
      'utf8'
    );
    fs.writeFileSync(
      path.join(sandboxDir, 'bundle.zip'),
      Buffer.from([0x50, 0x4b, 0x03, 0x04, 0x00, 0x01])
    );
    fs.writeFileSync(path.join(sandboxDir, 'batch_1.txt'), 'batch item 1', 'utf8');
    fs.writeFileSync(path.join(sandboxDir, 'batch_2.txt'), 'batch item 2', 'utf8');

    nodeTarget = await startInProcessNodeTarget({
      intercept: (req, res, next) => {
        const dispatch = () => {
          // Exclude stat probes and directory refreshes from chunk failures and resume assertions.
          const isUploadChunkRequest = Number(req.headers['content-length'] ?? 0) >= 16 * 1024;
          if (isUploadChunkRequest) {
            targetUploadChunkRequestCount++;
            if (targetFailAfterPassCount >= 0) {
              if (targetPassedCount >= targetFailAfterPassCount) {
                res.writeHead(503);
                res.end('simulated transient outage');
                return;
              }
              targetPassedCount++;
            }
          }
          next();
        };
        if (targetDelayMs > 0) {
          setTimeout(dispatch, targetDelayMs);
        } else {
          dispatch();
        }
      },
    });

    server = await startHeadlessServer('noone-e2e-fm-ws-');
    baseURL = server.baseURL;
    client = await createSessionClient(baseURL);

    const previewRes = await client.json<{ draft_id: string; script: { content: string } }>(
      'POST',
      '/api/scripts/preview',
      { runtime: 'nodejs' }
    );
    expect(previewRes.ok).toBeTruthy();
    nodeTarget.setMiddlewareFromCode(previewRes.data.script.content);

    const createRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'FM Local Node',
      runtime: 'nodejs',
      endpoint: nodeTarget.url,
      draft_id: previewRes.data.draft_id,
    });
    expect(createRes.status).toBe(201);
    createdSiteId = createRes.data.site.id;
  });

  test.afterAll(async () => {
    await nodeTarget?.stop();
    nodeTarget = null;
    await server?.stop();
    server = null;
    if (sandboxDir) fs.rmSync(sandboxDir, { recursive: true, force: true });
  });

  test('directory tree, quick locations, sorting, split viewer & text/binary chunk pagination', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    await page.goto(`${baseURL}/sites/${createdSiteId}?tab=files`);
    await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('fs-workbench')).toBeVisible();
    await expect(page.getByTestId('fs-file-tree')).toBeVisible();

    // 2b. Default directory opens at the target working directory with the Working Dir quick location selected
    const expectedWorkDir = fs.realpathSync(process.cwd());
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(expectedWorkDir, {
      timeout: 15_000,
    });
    const workingDirQuickBtn = page.getByTestId('fs-quick-path-working_dir');
    await expect(workingDirQuickBtn).toBeVisible({ timeout: 15_000 });
    await expect(workingDirQuickBtn).toHaveAttribute('data-active', 'true');
    await expect(workingDirQuickBtn).toHaveAttribute('aria-current', 'location');

    // 3. Navigate into sandbox directory & verify directory tree auto-expands and populates subdirectories
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
    await expect(workingDirQuickBtn).toHaveAttribute('data-active', 'false');

    // Clicking the Working Dir quick location navigates back and re-selects it
    await workingDirQuickBtn.click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(expectedWorkDir);
    await expect(workingDirQuickBtn).toHaveAttribute('data-active', 'true');
    await expect(workingDirQuickBtn).toHaveAttribute('aria-current', 'location');

    // Clicking Temp Dir quick location keeps selection synced even when OS resolves symlinks (e.g. /var -> /private/var)
    const tempDirQuickBtn = page.getByTestId('fs-quick-path-temp_dir');
    if ((await tempDirQuickBtn.count()) > 0) {
      await tempDirQuickBtn.click();
      await expect(tempDirQuickBtn).toHaveAttribute('data-active', 'true', { timeout: 10_000 });
      await expect(tempDirQuickBtn).toHaveAttribute('aria-current', 'location');
      await expect(workingDirQuickBtn).toHaveAttribute('data-active', 'false');
    }

    // Return to sandboxDir for the remaining file manager assertions
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
    await expect(page.getByTestId('fs-entry-app')).toBeVisible();
    await expect(page.getByTestId('fs-entry-README.md')).toBeVisible();
    await expect(page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app')}`)).toBeVisible();
    await expect(page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'logs')}`)).toBeVisible();

    const readVisibleEntryNames = async () =>
      page
        .locator('[data-testid="fs-entries-table"] tbody tr[data-testid^="fs-entry-"]')
        .evaluateAll((rows) =>
          rows.map((row) => (row.getAttribute('data-testid') || '').replace(/^fs-entry-/, ''))
        );

    // Directories must appear before files across default (name asc), name desc, and size desc sorts
    const defaultOrder = await readVisibleEntryNames();
    expect(defaultOrder.slice(0, 3)).toEqual(['app', 'logs', 'releases']);
    expect(new Set(defaultOrder.slice(3))).toEqual(
      new Set(['README.md', 'batch_1.txt', 'batch_2.txt', 'bundle.zip'])
    );

    await page.getByTestId('fs-sort-header-name').click();
    await expect
      .poll(async () => (await readVisibleEntryNames()).slice(0, 3))
      .toEqual(['releases', 'logs', 'app']);

    await page.getByTestId('fs-sort-header-size').click();
    await page.getByTestId('fs-sort-header-size').click();
    await expect
      .poll(async () => (await readVisibleEntryNames()).slice(0, 3))
      .toEqual(['app', 'logs', 'releases']);

    await page.getByTestId('fs-sort-header-name').click();
    await expect
      .poll(async () => (await readVisibleEntryNames()).slice(0, 3))
      .toEqual(['app', 'logs', 'releases']);

    // 4. Click folder in the left directory tree to navigate into /app
    await page
      .getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app')}`)
      .getByRole('button', { name: 'app', exact: true })
      .click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(path.join(sandboxDir, 'app'));
    await expect(page.getByTestId('fs-entry-server.ts')).toBeVisible();
    await expect(
      page.getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app', 'config')}`)
    ).toBeVisible();

    // 5. Open server.ts in split code-style viewer, verify small file hides chunk pagination, line-numbered content & maximize toggle
    await page.getByTestId('fs-name-btn-server.ts').click();
    await expect(page.getByTestId('fs-file-viewer')).toBeVisible();
    await expect(page.getByTestId('fs-file-content')).toContainText('export function start');
    await expect(page.getByTestId('fs-viewer-pagination')).toHaveCount(0);

    await page.getByTestId('fs-viewer-maximize-btn').click();
    await expect(page.getByTestId('fs-entries-table')).toHaveCount(0);
    await page.getByTestId('fs-viewer-maximize-btn').click();
    await expect(page.getByTestId('fs-entries-table')).toBeVisible();
    await page.getByTestId('fs-close-viewer-btn').click();
    await expect(page.getByTestId('fs-file-viewer')).toHaveCount(0);

    // 5b. Large text file chunk pagination: bytes prev/next/jump/tail/first/chunk-size + lines prev/next/jump/out-of-range/chunk-size
    await page
      .getByTestId(`fs-tree-node-${path.join(sandboxDir, 'logs')}`)
      .getByRole('button', { name: 'logs', exact: true })
      .click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(path.join(sandboxDir, 'logs'));
    await page.getByTestId('fs-name-btn-large_paged.log').click();
    await expect(page.getByTestId('fs-viewer-pagination')).toBeVisible();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 4');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-read-first-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-read-next-btn')).toBeEnabled();
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0001');

    await page.getByTestId('fs-read-next-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 2 / 4');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeEnabled();
    await expect(page.getByTestId('fs-file-content')).not.toContainText('LINE=0001');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0250');

    await page.getByTestId('fs-read-next-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 3 / 4');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0450');

    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 2 / 4');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0250');

    await page.getByTestId('fs-chunk-jump-input').fill('4');
    await page.getByTestId('fs-chunk-jump-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 4 / 4');
    await expect(page.getByTestId('fs-chunk-info')).toContainText('EOF');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0650');
    await expect(page.getByTestId('fs-read-next-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-read-prev-btn')).toBeEnabled();

    await page.getByTestId('fs-read-first-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 4');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0001');

    await page.getByTestId('fs-tail-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('EOF');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0650');
    await expect(page.getByTestId('fs-read-next-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-read-prev-btn')).toBeEnabled();

    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-read-next-btn')).toBeEnabled();
    await expect(page.getByTestId('fs-file-content')).not.toContainText('LINE=0650');

    // Switch bytes chunk size to 128 KiB and verify actual backend re-read with limit=131072, then back to 64 KiB
    await page.getByTestId('fs-read-first-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 4');
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→65536');
    const text128RespPromise = page.waitForResponse(
      (r) =>
        r.url().includes('/files/read') &&
        r.url().includes('limit=131072') &&
        r.request().method() === 'GET'
    );
    await page.getByTestId('fs-chunk-size-select').selectOption('131072');
    const text128Resp = await text128RespPromise;
    expect(text128Resp.ok()).toBeTruthy();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 2');
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→131072');
    const text64RespPromise = page.waitForResponse(
      (r) =>
        r.url().includes('/files/read') &&
        r.url().includes('limit=65536') &&
        r.request().method() === 'GET'
    );
    await page.getByTestId('fs-chunk-size-select').selectOption('65536');
    const text64Resp = await text64RespPromise;
    expect(text64Resp.ok()).toBeTruthy();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 4');
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→65536');

    // Lines mode: next -> prev -> line jump -> prev from jump -> out-of-range recovery -> line chunk size change
    await page.getByTestId('fs-mode-lines').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 1–200');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-read-next-btn')).toBeEnabled();
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0001');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0200');

    await page.getByTestId('fs-read-next-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 201–400');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeEnabled();
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0201');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0400');
    await expect(page.getByTestId('fs-file-content').locator('span').first()).toHaveText('201');

    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 1–200');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeDisabled();
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0001');

    await page.getByTestId('fs-chunk-jump-input').fill('550');
    await page.getByTestId('fs-chunk-jump-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 550–650');
    await expect(page.getByTestId('fs-chunk-info')).toContainText('EOF');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0550');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0650');
    await expect(page.getByTestId('fs-read-next-btn')).toBeDisabled();

    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 350–549');
    await expect(page.getByTestId('fs-file-content')).toContainText('LINE=0350');
    await expect(page.getByTestId('fs-read-next-btn')).toBeEnabled();

    await page.getByTestId('fs-chunk-jump-input').fill('9999');
    await page.getByTestId('fs-chunk-jump-btn').click();
    await expect(page.getByTestId('fs-file-content')).toContainText('past EOF');
    await expect(page.getByTestId('fs-read-first-btn')).toBeEnabled();
    await page.getByTestId('fs-read-first-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 1–200');

    await page.getByTestId('fs-chunk-size-select').selectOption('500');
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 1–500');
    await page.getByTestId('fs-read-next-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 501–650');
    await expect(page.getByTestId('fs-read-next-btn')).toBeDisabled();
    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Lines 1–500');

    // 5c. Large binary file hex dump chunk pagination (prev/next, chunk-size re-read with full hex dump, lines mode disabled)
    await page
      .getByTestId(`fs-tree-node-${path.join(sandboxDir, 'releases')}`)
      .getByRole('button', { name: 'releases', exact: true })
      .click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(
      path.join(sandboxDir, 'releases')
    );
    await page.getByTestId('fs-name-btn-large_blob.bin').click();
    await expect(page.getByTestId('fs-binary-notice')).toBeVisible();
    await expect(page.getByTestId('fs-mode-lines')).toBeDisabled();
    await expect(page.getByTestId('fs-viewer-pagination')).toBeVisible();
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→65536');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('00000000');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('CHUNK0MK');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('0000fff8');
    await expect(page.getByTestId('fs-hex-dump')).not.toContainText('CHUNK1MK');

    // Switch binary chunk size from 64 KiB -> 128 KiB -> verify actual backend re-read & expanded hex dump containing CHUNK1MK
    const bin128RespPromise = page.waitForResponse(
      (r) =>
        r.url().includes('/files/read') &&
        r.url().includes('limit=131072') &&
        r.request().method() === 'GET'
    );
    await page.getByTestId('fs-chunk-size-select').selectOption('131072');
    const bin128Resp = await bin128RespPromise;
    expect(bin128Resp.ok()).toBeTruthy();
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→131072');
    await expect(page.getByTestId('fs-chunk-info')).toContainText('Chunk 1 / 2');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('CHUNK0MK');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('CHUNK1MK');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('0001fff8');

    // Switch back to 64 KiB and verify prev/next stepping across binary chunks
    const bin64RespPromise = page.waitForResponse(
      (r) =>
        r.url().includes('/files/read') &&
        r.url().includes('limit=65536') &&
        r.request().method() === 'GET'
    );
    await page.getByTestId('fs-chunk-size-select').selectOption('65536');
    const bin64Resp = await bin64RespPromise;
    expect(bin64Resp.ok()).toBeTruthy();
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→65536');
    await expect(page.getByTestId('fs-hex-dump')).not.toContainText('CHUNK1MK');

    await page.getByTestId('fs-read-next-btn').click();
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('65536→131072');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('00010000');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('CHUNK1MK');
    await expect(page.getByTestId('fs-read-prev-btn')).toBeEnabled();

    await page.getByTestId('fs-read-prev-btn').click();
    await expect(page.getByTestId('fs-viewer-meta')).toContainText('0→65536');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('00000000');
    await expect(page.getByTestId('fs-hex-dump')).toContainText('CHUNK0MK');

    await page.getByTestId('fs-close-viewer-btn').click();
    await expect(page.getByTestId('fs-file-viewer')).toHaveCount(0);

    await page.getByTestId('fs-tree-toggle').click();
    await expect(page.getByTestId('fs-file-tree')).toHaveCount(0);
    await page.getByTestId('fs-tree-toggle').click();
    await expect(page.getByTestId('fs-file-tree')).toBeVisible();

    await page.getByTestId('fs-parent-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
    expect(consoleErrors).toEqual([]);
  });

  test('batch delete, archive pack, async transfers, cancel/retry, overwrite conflict & checkpoint resume', async ({
    page,
  }) => {
    test.slow();
    const consoleErrors = attachConsoleErrorCollector(page, {
      ignore: (msg) => msg.includes('409 (Conflict)'),
    });
    await openSandboxFiles(page);

    await page.getByTestId('fs-select-batch_1.txt').click();
    await page.getByTestId('fs-select-batch_2.txt').click();
    await expect(page.getByTestId('fs-batch-bar')).toContainText('2 selected');
    await page.getByTestId('fs-batch-delete-btn').click();
    await expect(page.getByTestId('fs-batch-delete-modal')).toBeVisible();
    await page.getByTestId('fs-confirm-batch-delete-btn').click();
    await expect(page.getByTestId('toast-container')).toContainText('Deleted 2 selected item(s)');
    await expect(page.getByTestId('fs-entry-batch_1.txt')).toHaveCount(0);
    await expect(page.getByTestId('fs-entry-batch_2.txt')).toHaveCount(0);

    // 7b. Pack a file into a ZIP archive via archive.pack on live Node.js target & clean up
    await page.getByTestId('fs-more-README.md').click();
    await page.getByTestId('fs-archive-README.md').click();
    await expect(page.getByTestId('fs-archive-modal')).toBeVisible();
    await page.getByTestId('fs-archive-submit').click();
    await expect(page.getByTestId('fs-entry-README.md.zip')).toBeVisible({ timeout: 20_000 });
    const nodeZipBytes = fs.readFileSync(path.join(sandboxDir, 'README.md.zip'));
    expect(nodeZipBytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x03, 0x04]))).toBe(true);
    await page.getByTestId('fs-more-README.md.zip').click();
    await page.getByTestId('fs-delete-README.md.zip').click();
    await expect(page.getByTestId('fs-delete-modal')).toBeVisible();
    await page.getByTestId('fs-confirm-delete-btn').click();
    await expect(page.getByTestId('fs-entry-README.md.zip')).toHaveCount(0, { timeout: 15_000 });

    // 8. Configure custom chunk size (16 KiB) + MD5 verification via Transfer Settings dialog
    await page.getByTestId('fs-transfer-settings-btn').click();
    await expect(page.getByTestId('fs-transfer-settings-modal')).toBeVisible();
    await page.getByTestId('fm-xfer-chunk-preset-16').click();
    await page.getByTestId('fm-xfer-checksum-md5').click();
    await page.getByTestId('fm-xfer-done-btn').click();
    await expect(page.getByTestId('fs-transfer-settings-btn')).toContainText('16 KiB');
    await expect(page.getByTestId('fs-transfer-settings-btn')).toContainText('MD5');

    // 9. Async non-blocking upload under throttled target latency: browse & view another file WHILE upload runs!
    const asyncUploadName = 'async_md5_payload.bin';
    const asyncUploadDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-async-'));
    const asyncUploadTmp = path.join(asyncUploadDir, asyncUploadName);
    const asyncBuf = crypto.randomBytes(96 * 1024); // 6 chunks at 16 KiB
    const asyncMd5 = crypto.createHash('md5').update(asyncBuf).digest('hex');
    fs.writeFileSync(asyncUploadTmp, asyncBuf);

    targetDelayMs = 160;
    // Hold foreground navigation until the upload-triggered refresh starts to exercise response ordering.
    let releaseAppNavigation: () => void = () => {};
    const rootRefreshStarted = new Promise<void>((resolve) => {
      releaseAppNavigation = resolve;
    });
    await page.route(`**/api/sites/${createdSiteId}/files/list?*`, async (route) => {
      const requestedPath = new URL(route.request().url()).searchParams.get('path');
      if (requestedPath === path.join(sandboxDir, 'app')) {
        await rootRefreshStarted;
      } else if (requestedPath === sandboxDir) {
        releaseAppNavigation();
      }
      await route.continue();
    });
    try {
      await page.getByTestId('fs-upload-input').setInputFiles(asyncUploadTmp);
      const uploadToast = page
        .getByTestId('toast-container')
        .locator('[data-sonner-toast]')
        .first();
      await expect(uploadToast).toBeVisible({ timeout: 5_000 });
      await expect(uploadToast).toHaveAttribute('data-toast-kind', 'status');
      await expect(uploadToast).toHaveAttribute('data-toast-tone', 'info');
      await expect(uploadToast).toContainText(`Started uploading ${asyncUploadName}.`);
      await expect(page.getByTestId('fs-transfer-active-banner')).toBeVisible({ timeout: 10_000 });

      // While upload is actively transferring in the background, navigate into /app and view server.ts without blocking
      await page
        .getByTestId(`fs-tree-node-${path.join(sandboxDir, 'app')}`)
        .getByRole('button', { name: 'app', exact: true })
        .click();
      await expect(page.getByTestId('fs-resolved-path')).toHaveText(path.join(sandboxDir, 'app'), {
        timeout: 10_000,
      });
      await page.getByTestId('fs-name-btn-server.ts').click();
      await expect(page.getByTestId('fs-file-viewer')).toBeVisible({ timeout: 10_000 });
      await expect(page.getByTestId('fs-file-content')).toContainText('export function start');

      // Wait for background MD5 upload completion toast while staying on /app
      await expect(page.getByTestId('toast-container')).toContainText(asyncMd5.slice(0, 16), {
        timeout: 20_000,
      });
    } finally {
      await page.unroute(`**/api/sites/${createdSiteId}/files/list?*`);
      targetDelayMs = 0;
      fs.rmSync(asyncUploadDir, { recursive: true, force: true });
    }

    // Verify uploaded file bytes on sandbox disk match exactly
    const uploadedOnDisk = fs.readFileSync(path.join(sandboxDir, asyncUploadName));
    expect(crypto.createHash('md5').update(uploadedOnDisk).digest('hex')).toBe(asyncMd5);

    // Navigate back to sandboxDir and trigger an async workspace download with checksum disabled + 32 KiB chunks
    await page.getByTestId('fs-close-viewer-btn').click();
    await page.getByTestId('fs-parent-btn').click();
    await expect(page.getByTestId(`fs-entry-${asyncUploadName}`)).toBeVisible({ timeout: 10_000 });

    await page.getByTestId('fs-transfer-settings-btn').click();
    await page.getByTestId('fm-xfer-chunk-input').fill('32');
    await page.getByTestId('fm-xfer-checksum-none').click();
    await page.getByTestId('fm-xfer-done-btn').click();
    await expect(page.getByTestId('fs-transfer-settings-btn')).toContainText('32 KiB');

    await page.getByTestId(`fs-more-${asyncUploadName}`).click();
    await page.getByTestId(`fs-save-dl-${asyncUploadName}`).click();
    await expect(page.getByTestId('toast-container')).toContainText('checksum disabled', {
      timeout: 15_000,
    });

    // 10. Open File Transfers sub-view via toolbar button (no standalone sidebar item) & verify tasks, parameters, filtering, and actions
    await expect(page.getByTestId('site-nav-transfers')).toHaveCount(0);
    await page.getByTestId('fs-open-transfers-btn').click();
    await expect(page.getByTestId('file-transfers-view')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('site-nav-files')).toHaveAttribute('aria-current', 'page');
    expect(page.url()).toContain('tab=files');
    expect(page.url()).toContain('view=transfers');
    await expect(page.getByTestId('xfer-stat-completed')).toHaveText('2');
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`)).toHaveCount(2);

    // Filter uploads vs downloads
    await page.getByTestId('xfer-tab-uploads').click();
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`)).toHaveCount(1);
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`).first()).toContainText('16 KiB');
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`).first()).toContainText('MD5');
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`).first()).toContainText(
      asyncMd5.slice(0, 16)
    );

    await page.getByTestId('xfer-tab-downloads').click();
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`)).toHaveCount(1);
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`).first()).toContainText('32 KiB');
    await expect(page.getByTestId(`xfer-row-${asyncUploadName}`).first()).toContainText(
      'No Verify'
    );

    await page.getByTestId('xfer-tab-all').click();

    // 11. Test mid-flight cancel + retry with updated settings (re-enable checksum + MD5 + 16 KiB) directly on Transfers page
    await page.getByTestId('xfer-settings-toggle').click();
    await page.getByTestId('xfer-page-checksum-md5').click();
    await page.getByTestId('xfer-page-chunk-preset-16').click();

    targetDelayMs = 2_000;
    try {
      await page.getByTestId('xfer-new-download-btn').click();
      await expect(page.getByTestId('xfer-download-modal')).toBeVisible();
      await page
        .getByTestId('xfer-download-path-input')
        .fill(path.join(sandboxDir, asyncUploadName));
      await page.getByTestId('xfer-download-dest-browser').click();
      await page.getByTestId('xfer-download-saveas-input').fill('canceled_then_retried.bin');
      await page.getByTestId('xfer-download-submit-btn').click();

      const downloadToast = page
        .getByTestId('toast-container')
        .locator('[data-sonner-toast]')
        .first();
      await expect(downloadToast).toBeVisible({ timeout: 5_000 });
      await expect(downloadToast).toHaveAttribute('data-toast-kind', 'status');
      await expect(downloadToast).toHaveAttribute('data-toast-tone', 'info');
      await expect(downloadToast).toContainText(`Started downloading ${asyncUploadName}.`);

      const cancelBtn = page.locator('[data-testid^="xfer-cancel-"]').first();
      await expect(cancelBtn).toBeVisible({ timeout: 10_000 });
      // Transient download-started toast auto-dismisses while the transfer is still running
      await expect(page.getByTestId('toast-container').locator('[data-sonner-toast]')).toHaveCount(
        0,
        {
          timeout: 7_000,
        }
      );
      await expect(cancelBtn).toBeVisible();
      const cancelTestId = await cancelBtn.getAttribute('data-testid');
      const canceledTaskId = cancelTestId?.slice('xfer-cancel-'.length);
      expect(canceledTaskId).toBeTruthy();
      const cancelResponsePromise = page.waitForResponse(
        (r) =>
          r
            .url()
            .endsWith(`/api/sites/${createdSiteId}/files/transfers/${canceledTaskId}/cancel`) &&
          r.request().method() === 'POST'
      );
      await cancelBtn.click();
      const cancelResponse = await cancelResponsePromise;
      expect(cancelResponse.status(), await cancelResponse.text()).toBe(200);
      await expect(page.getByTestId('xfer-stat-canceled')).toHaveText('1', { timeout: 10_000 });

      await page.getByTestId(`xfer-expand-${canceledTaskId}`).click();
      const canceledDetail = page.getByTestId(`xfer-detail-${canceledTaskId}`);
      await expect(canceledDetail).toBeVisible();
      await expect(canceledDetail.locator('dt')).toContainText([
        'Created',
        'Started',
        'Finished',
        'Duration',
        'Task ID',
        'Chunk Policy',
      ]);
    } finally {
      targetDelayMs = 0;
    }

    const retryBtn = page.locator('[data-testid^="xfer-retry-"]').first();
    await expect(retryBtn).toBeVisible({ timeout: 5_000 });
    await retryBtn.click();
    await expect(page.getByTestId('xfer-stat-completed')).toHaveText('3', { timeout: 15_000 });

    expect(consoleErrors).toEqual([]);

    // 12. Upload from Transfers page with overwrite unchecked against existing file -> conflict modal -> confirm overwrite
    const conflictName = 'README.md';
    const conflictDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-conflict-'));
    const conflictTmp = path.join(conflictDir, conflictName);
    const overwrittenContent = '# Overwritten via Transfers Conflict Modal\n';
    fs.writeFileSync(conflictTmp, overwrittenContent, 'utf8');
    try {
      await page.getByTestId('xfer-new-upload-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeVisible();
      await page.getByTestId('xfer-upload-dir-input').fill(sandboxDir);
      await page.getByTestId('xfer-upload-file-input').setInputFiles(conflictTmp);
      await expect(page.getByTestId('xfer-upload-overwrite-check')).not.toBeChecked();
      await page.getByTestId('xfer-upload-submit-btn').click();

      await expect(page.getByTestId('xfer-overwrite-modal')).toBeVisible({ timeout: 10_000 });
      await expect(page.getByTestId('xfer-overwrite-modal')).toContainText(conflictName);
      await expect(page.getByTestId('xfer-overwrite-modal')).toContainText(sandboxDir);
      await expect(page.getByTestId('xfer-overwrite-modal')).not.toContainText('{name}');
      await page.getByTestId('xfer-confirm-overwrite-btn').click();
      await expect(page.getByTestId('xfer-stat-completed')).toHaveText('4', { timeout: 15_000 });
      expect(fs.readFileSync(path.join(sandboxDir, conflictName), 'utf8')).toBe(overwrittenContent);
    } finally {
      fs.rmSync(conflictDir, { recursive: true, force: true });
    }

    // 12b. Mid-transfer failure preserves checkpoint -> UI shows resumable checkpoint & chunk retry count -> Resume finishes only remaining chunks
    const resumeUploadName = 'resumed_upload.bin';
    const resumeUploadDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-fm-resume-'));
    const resumeUploadTmp = path.join(resumeUploadDir, resumeUploadName);
    const resumePayload = Buffer.alloc(320 * 1024); // 10 chunks at 32 KiB
    for (let i = 0; i < resumePayload.length; i++) {
      resumePayload[i] = (i * 31 + 7) & 0xff;
    }
    fs.writeFileSync(resumeUploadTmp, resumePayload);
    try {
      // Use 32 KiB chunks and one retry: 6 chunks (192 KiB) succeed before the simulated 503 outage.
      await page.getByTestId('xfer-page-chunk-input').fill('32');
      await page.getByTestId('xfer-page-retries-preset-1').click();
      await expect(page.getByTestId('xfer-page-retries-input')).toHaveValue('1');
      targetPassedCount = 0;
      targetFailAfterPassCount = 6;

      await page.getByTestId('xfer-new-upload-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeVisible();
      await page.getByTestId('xfer-upload-dir-input').fill(sandboxDir);
      await page.getByTestId('xfer-upload-file-input').setInputFiles(resumeUploadTmp);
      await page.getByTestId('xfer-upload-submit-btn').click();

      const failedRow = page.getByTestId(`xfer-row-${resumeUploadName}`);
      await expect(failedRow).toBeVisible({ timeout: 10_000 });
      await expect(failedRow.locator('[data-testid^="xfer-status-"]')).toContainText(
        /Failed|失败/,
        {
          timeout: 20_000,
        }
      );
      await expect(failedRow.locator('[data-testid^="xfer-resumable-"]')).toBeVisible({
        timeout: 5_000,
      });
      await expect(failedRow.locator('[data-testid^="xfer-retries-"]')).toContainText(/1/, {
        timeout: 5_000,
      });
      await expect(failedRow.locator('[data-testid^="xfer-restart-"]')).toBeVisible({
        timeout: 5_000,
      });

      // Restore target server and resume from the failed chunk (192 KiB -> 320 KiB = 4 remaining chunks)
      targetFailAfterPassCount = -1;
      const chunksBeforeResume = targetUploadChunkRequestCount;
      await failedRow.locator('[data-testid^="xfer-retry-"]').click();

      await expect(failedRow.locator('[data-testid^="xfer-status-"]')).toContainText(
        /Completed|已完成/,
        {
          timeout: 15_000,
        }
      );
      await expect(page.getByTestId('xfer-stat-completed')).toHaveText('5', { timeout: 10_000 });
      await assertVisibleBadgesUnclipped(page, 'file-transfers-table');
      expect(fs.readFileSync(path.join(sandboxDir, resumeUploadName)).equals(resumePayload)).toBe(
        true
      );
      const resumeChunks = targetUploadChunkRequestCount - chunksBeforeResume;
      expect(resumeChunks).toBe(4);
    } finally {
      targetFailAfterPassCount = -1;
      fs.rmSync(path.dirname(resumeUploadTmp), { recursive: true, force: true });
    }

    // Delete a single finished task -> requires confirmation dialog (cancel preserves row, confirm removes it)
    const firstDeleteBtn = page.locator('[data-testid^="xfer-delete-"]').first();
    await expect(firstDeleteBtn).toBeVisible();
    await firstDeleteBtn.click();
    await expect(page.getByTestId('xfer-delete-modal')).toBeVisible();
    await page.getByTestId('xfer-delete-modal').getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByTestId('xfer-delete-modal')).toBeHidden();
    await expect(page.getByTestId('xfer-stat-completed')).toHaveText('5');

    await firstDeleteBtn.click();
    await expect(page.getByTestId('xfer-delete-modal')).toBeVisible();
    await page.getByTestId('xfer-confirm-delete-btn').click();
    await expect(page.getByTestId('xfer-delete-modal')).toBeHidden();
    await expect(page.getByTestId('xfer-stat-completed')).toHaveText('4', { timeout: 10_000 });

    // Clear finished tasks -> requires confirmation dialog
    await page.getByTestId('xfer-clear-finished-btn').click();
    await expect(page.getByTestId('xfer-clear-finished-modal')).toBeVisible();
    await page.getByTestId('xfer-confirm-clear-finished-btn').click();
    await expect(page.getByTestId('xfer-clear-finished-modal')).toBeHidden();
    await expect(page.getByTestId('xfer-empty-state')).toBeVisible({ timeout: 10_000 });

    // Return to File Browser via sub-view back button -> preserves current directory without remounting
    await page.getByTestId('xfer-back-to-files-btn').click();
    await expect(page.getByTestId('file-transfers-view')).toHaveCount(0);
    await expect(page.getByTestId('file-manager-view')).toBeVisible();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);
    expect(page.url()).not.toContain('view=transfers');

    // Re-open transfers and verify clicking the File Manager sidebar item also returns to file browser
    await page.getByTestId('fs-open-transfers-btn').click();
    await expect(page.getByTestId('file-transfers-view')).toBeVisible();
    await page.getByTestId('site-nav-files').click();
    await expect(page.getByTestId('file-transfers-view')).toHaveCount(0);
    await expect(page.getByTestId('file-manager-view')).toBeVisible();

    expect(consoleErrors).toEqual([]);
  });

  test('long directory tree auto-scroll, new file dialog layout & file attributes', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await openSandboxFiles(page);
    const expectedWorkDir = fs.realpathSync(process.cwd());
    const workingDirQuickBtn = page.getByTestId('fs-quick-path-working_dir');

    const scrollRootDir = path.join(sandboxDir, 'scroll_tree_root');
    fs.mkdirSync(scrollRootDir, { recursive: true });
    for (let i = 0; i < 45; i++) {
      fs.mkdirSync(path.join(scrollRootDir, `dir_${String(i).padStart(2, '0')}`), {
        recursive: true,
      });
    }
    const deepTailDir = path.join(scrollRootDir, 'zz_scroll_tail');
    fs.mkdirSync(deepTailDir, { recursive: true });

    await page.getByTestId('fs-path-input').fill(scrollRootDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(scrollRootDir);
    await expect(page.getByTestId(`fs-tree-node-${deepTailDir}`)).toBeVisible();

    const treeScroll = page.getByTestId('fs-tree-scroll');
    await expect
      .poll(() => treeScroll.evaluate((el) => el.scrollHeight > el.clientHeight))
      .toBe(true);

    const isSelectedRowInView = async () =>
      treeScroll.evaluate((container) => {
        const row = container.querySelector('[data-selected="true"]');
        if (!row) return false;
        const cRect = container.getBoundingClientRect();
        const rRect = row.getBoundingClientRect();
        return rRect.top >= cRect.top - 1 && rRect.bottom <= cRect.bottom + 1;
      });

    // Navigate to a directory far down the overflowing tree -> tree container scrolls down to reveal it
    await page.getByTestId('fs-path-input').fill(deepTailDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(deepTailDir);
    await expect.poll(() => treeScroll.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
    await expect.poll(isSelectedRowInView).toBe(true);

    // Manually scroll back to the top, then trigger Locate Current Dir -> scrolls back down to the selected node
    await treeScroll.evaluate((el) => {
      el.scrollTop = 0;
    });
    await expect.poll(isSelectedRowInView).toBe(false);
    await page.getByTestId('fs-tree-locate-btn').click();
    await expect.poll(isSelectedRowInView).toBe(true);

    // Scroll tree away from the selected directory, then click the Working Dir quick location -> scrolls back into view
    await treeScroll.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    await workingDirQuickBtn.click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(expectedWorkDir);
    await expect(workingDirQuickBtn).toHaveAttribute('data-active', 'true');
    await expect.poll(isSelectedRowInView).toBe(true);

    // 14. New File dialog stays within viewport, is widened, and scrolls internally with long content
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir);

    const longFileName = 'long_scroll_test.txt';
    const longFileContent = Array.from(
      { length: 180 },
      (_, i) =>
        `Line ${String(i + 1).padStart(3, '0')}: sample long configuration content for scrolling verification`
    ).join('\n');

    await page.getByTestId('fs-new-file-btn').click();
    const newFileModal = page.getByTestId('fs-new-file-modal');
    await expect(newFileModal).toBeVisible();
    await page.getByTestId('fs-new-file-path').fill(longFileName);
    const newFileTextarea = page.getByTestId('fs-new-file-content');
    await newFileTextarea.fill(longFileContent);

    const layoutMetrics = await newFileModal.evaluate((modal) => {
      const fieldGroup = modal.querySelector('[data-slot="field-group"]') as HTMLElement;
      const textarea = modal.querySelector(
        '[data-testid="fs-new-file-content"]'
      ) as HTMLTextAreaElement;
      const submitBtn = modal.querySelector(
        '[data-testid="fs-new-file-submit"]'
      ) as HTMLButtonElement;
      const modalRect = modal.getBoundingClientRect();
      const submitRect = submitBtn.getBoundingClientRect();
      textarea.scrollTop = 240;
      return {
        viewportWidth: window.innerWidth,
        viewportHeight: window.innerHeight,
        modalWidth: modalRect.width,
        modalTop: modalRect.top,
        modalBottom: modalRect.bottom,
        modalOverflowY: getComputedStyle(modal).overflowY,
        fieldGroupOverflowY: getComputedStyle(fieldGroup).overflowY,
        submitBottom: submitRect.bottom,
        textareaClientHeight: textarea.clientHeight,
        textareaScrollHeight: textarea.scrollHeight,
        textareaScrollTop: textarea.scrollTop,
      };
    });

    expect(layoutMetrics.modalWidth).toBeGreaterThanOrEqual(700);
    expect(layoutMetrics.modalTop).toBeGreaterThanOrEqual(0);
    expect(layoutMetrics.modalBottom).toBeLessThanOrEqual(layoutMetrics.viewportHeight);
    expect(layoutMetrics.modalOverflowY).toBe('hidden');
    expect(layoutMetrics.fieldGroupOverflowY).toBe('visible');
    expect(layoutMetrics.submitBottom).toBeLessThanOrEqual(layoutMetrics.viewportHeight);
    expect(layoutMetrics.textareaScrollHeight).toBeGreaterThan(layoutMetrics.textareaClientHeight);
    expect(layoutMetrics.textareaScrollTop).toBeGreaterThan(0);

    await page.getByTestId('fs-new-file-submit').click();
    await expect(newFileModal).toBeHidden({ timeout: 10_000 });
    expect(fs.readFileSync(path.join(sandboxDir, longFileName), 'utf8')).toBe(longFileContent);

    // 15. File Attributes dialog modifies octal permissions and mtime on the live Node target
    const attrTargetPath = path.join(sandboxDir, longFileName);
    await page.getByTestId(`fs-entry-${longFileName}`).click({ button: 'right' });
    await expect(page.getByTestId('fs-context-menu')).toBeVisible();
    await page.getByTestId('fs-context-attributes').click();
    await expect(page.getByTestId('fs-attributes-modal')).toBeVisible();
    await page.getByTestId('fs-attributes-octal').fill('0640');
    await page.getByTestId('fs-attributes-mtime').fill('2025-01-15T12:00:00');
    await page.getByTestId('fs-attributes-submit').click();
    await expect(page.getByTestId('fs-attributes-modal')).toBeHidden({ timeout: 10_000 });
    expect(fs.statSync(attrTargetPath).mode & 0o777).toBe(0o640);
    expect(consoleErrors).toEqual([]);
  });

  test('copy dialog, cross-directory clipboard, archive inspector & unsafe ZIP block', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await openSandboxFiles(page);

    const copySourceName = 'copy_e2e_src.txt';
    const copySourceBody = 'e2e-copy-and-archive-fixture-payload';
    fs.writeFileSync(path.join(sandboxDir, copySourceName), copySourceBody, 'utf8');
    const clipboardDestDir = path.join(sandboxDir, 'clipboard_dest');
    fs.mkdirSync(clipboardDestDir, { recursive: true });
    await page.getByTestId('fs-refresh-btn').click();
    await expect(page.getByTestId(`fs-entry-${copySourceName}`)).toBeVisible({ timeout: 10_000 });

    // 16a. Copy file via Copy Dialog
    await page.getByTestId(`fs-more-${copySourceName}`).click();
    await page.getByTestId(`fs-copy-${copySourceName}`).click();
    await expect(page.getByTestId('fs-copy-modal')).toBeVisible();
    const copiedFileName = 'copy_e2e_cloned.txt';
    await page.getByTestId('fs-copy-input').fill(path.join(sandboxDir, copiedFileName));
    await page.getByTestId('fs-copy-submit').click();
    await expect(page.getByTestId('fs-copy-modal')).toBeHidden({ timeout: 10_000 });
    await expect(page.getByTestId(`fs-entry-${copiedFileName}`)).toBeVisible({ timeout: 10_000 });
    expect(fs.readFileSync(path.join(sandboxDir, copiedFileName), 'utf8')).toBe(copySourceBody);

    // 16b. Cross-directory clipboard Copy & Cut/Move paste
    await page.getByTestId(`fs-entry-${copySourceName}`).click({ button: 'right' });
    await expect(page.getByTestId('fs-context-menu')).toBeVisible();
    await page.getByTestId('fs-context-clipboard-copy').click();
    await expect(page.getByTestId('fs-clipboard-bar')).toBeVisible();
    await expect(page.getByTestId('fs-clipboard-bar')).toHaveAttribute('data-mode', 'copy');

    await page.getByTestId('fs-path-input').fill(clipboardDestDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(clipboardDestDir, {
      timeout: 10_000,
    });
    await page.getByTestId('fs-clipboard-paste-btn').click();
    await expect(page.getByTestId(`fs-entry-${copySourceName}`)).toBeVisible({ timeout: 10_000 });
    expect(fs.readFileSync(path.join(clipboardDestDir, copySourceName), 'utf8')).toBe(
      copySourceBody
    );
    expect(fs.existsSync(path.join(sandboxDir, copySourceName))).toBe(true);
    await page.getByTestId('fs-clipboard-clear-btn').click();
    await expect(page.getByTestId('fs-clipboard-bar')).toHaveCount(0);

    // Cut/Move the cloned file from sandboxDir into clipboardDestDir
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir, { timeout: 10_000 });
    await page.getByTestId(`fs-entry-${copiedFileName}`).click({ button: 'right' });
    await page.getByTestId('fs-context-clipboard-move').click();
    await expect(page.getByTestId('fs-clipboard-bar')).toHaveAttribute('data-mode', 'move');

    await page.getByTestId('fs-path-input').fill(clipboardDestDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(clipboardDestDir, {
      timeout: 10_000,
    });
    await page.getByTestId('fs-clipboard-paste-btn').click();
    await expect(page.getByTestId(`fs-entry-${copiedFileName}`)).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId('fs-clipboard-bar')).toHaveCount(0);
    expect(fs.existsSync(path.join(sandboxDir, copiedFileName))).toBe(false);
    expect(fs.readFileSync(path.join(clipboardDestDir, copiedFileName), 'utf8')).toBe(
      copySourceBody
    );

    // 16c. Create a valid ZIP, inspect entries with preflight safe banner, and extract into a new subfolder
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir, { timeout: 10_000 });
    await page.getByTestId(`fs-more-${copySourceName}`).click();
    await page.getByTestId(`fs-archive-${copySourceName}`).click();
    await expect(page.getByTestId('fs-archive-modal')).toBeVisible();
    const validZipName = 'e2e_valid_bundle.zip';
    await page.getByTestId('fs-archive-output').fill(path.join(sandboxDir, validZipName));
    await page.getByTestId('fs-archive-submit').click();
    await expect(page.getByTestId(`fs-entry-${validZipName}`)).toBeVisible({ timeout: 15_000 });

    await page.getByTestId(`fs-more-${validZipName}`).click();
    await page.getByTestId(`fs-inspect-archive-${validZipName}`).click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeVisible();
    await expect(page.getByTestId('fs-archive-safety-banner')).toHaveAttribute(
      'data-safe',
      'true',
      {
        timeout: 15_000,
      }
    );
    await expect(page.getByTestId('fs-archive-entries-table')).toContainText(copySourceName);
    const extractedSubdir = path.join(sandboxDir, 'e2e_extracted_ok');
    await page.getByTestId('fs-archive-extract-output').fill(extractedSubdir);
    await page.getByTestId('fs-archive-extract-submit').click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeHidden({ timeout: 15_000 });
    expect(fs.readFileSync(path.join(extractedSubdir, copySourceName), 'utf8')).toBe(
      copySourceBody
    );

    const evilZipName = 'evil_traversal.zip';
    const evilZipPath = path.join(sandboxDir, evilZipName);
    fs.writeFileSync(
      evilZipPath,
      buildStoredZip([
        { name: '../escaped_evil.txt', data: 'pwn', unixMode: 0o100644 },
        { name: 'evil_sym', data: '../../etc/passwd', unixMode: 0o120777 },
      ])
    );
    await page.getByTestId('fs-refresh-btn').click();
    await expect(page.getByTestId(`fs-entry-${evilZipName}`)).toBeVisible({ timeout: 10_000 });
    await page.getByTestId(`fs-more-${evilZipName}`).click();
    await page.getByTestId(`fs-inspect-archive-${evilZipName}`).click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeVisible();
    await expect(page.getByTestId('fs-archive-safety-banner')).toHaveAttribute(
      'data-safe',
      'false',
      {
        timeout: 15_000,
      }
    );
    await expect(page.getByTestId('fs-archive-unsafe-reason').first()).toBeVisible();
    await expect(page.getByTestId('fs-archive-extract-submit')).toBeDisabled();
    await page
      .getByTestId('fs-archive-inspector-modal')
      .getByRole('button', { name: 'Close' })
      .first()
      .click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeHidden();

    const blockedExtractDir = path.join(sandboxDir, 'evil_extract_blocked');
    const blockedResp = await client!.json<{ error_code: string }>(
      'POST',
      `/api/sites/${createdSiteId}/files/archive/extract`,
      {
        archive: evilZipPath,
        output: blockedExtractDir,
        overwrite: true,
      }
    );
    expect(blockedResp.status).toBe(422);
    expect(blockedResp.data.error_code).toBe('unsafe_archive_entry');
    expect(fs.existsSync(blockedExtractDir)).toBe(false);
    expect(fs.existsSync(path.join(sandboxDir, 'escaped_evil.txt'))).toBe(false);

    // N-03: Node.js filesystem root '/' lists cleanly without setattr-root error
    await page.getByTestId('fs-path-input').fill('/');
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText('/', { timeout: 10_000 });
    await expect(page.getByTestId('fs-entries-table')).toBeVisible();

    // N-04: New Folder rejects relative parent traversal '../escape' with inline error and disabled submit
    await page.getByTestId('fs-path-input').fill(sandboxDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toHaveText(sandboxDir, { timeout: 10_000 });
    await page.getByTestId('fs-mkdir-btn').click();
    await expect(page.getByTestId('fs-mkdir-modal')).toBeVisible();
    await page.getByTestId('fs-mkdir-path').fill('../escape');
    await expect(page.getByTestId('fs-mkdir-path-error')).toBeVisible();
    await expect(page.getByTestId('fs-mkdir-submit')).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('fs-mkdir-modal')).toBeHidden();

    expect(consoleErrors).toEqual([]);
  });

  test('site transfer profile persistence, random chunks, jitter, per-chunk MD5, staging, rename conflict and chunk telemetry', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    await page.goto(`${baseURL}/sites/${createdSiteId}?tab=files&view=transfers`);
    await expect(page.getByTestId('file-transfers-view')).toBeVisible({ timeout: 20_000 });

    // 1. Enable site-specific transfer profile and configure Tier 1/2/3 options
    await page.getByTestId('xfer-settings-toggle').click();
    const prefSavedPromise = page.waitForResponse(
      (res) =>
        res.url().includes(`/api/sites/${createdSiteId}/preferences`) &&
        res.request().method() === 'PUT' &&
        res.ok()
    );
    await page.getByTestId('xfer-page-site-scope-switch').click();
    await prefSavedPromise;
    await expect(page.getByTestId('xfer-page-scope-badge')).toContainText('Site Profile');

    await page.getByTestId('xfer-page-chunk-mode-random').click();
    await page.getByTestId('xfer-page-min-chunk-input').fill('16');
    await page.getByTestId('xfer-page-max-chunk-input').fill('48');

    await page.getByTestId('xfer-page-delay-switch').click();
    await page.getByTestId('xfer-page-min-delay-input').fill('10');
    await page.getByTestId('xfer-page-max-delay-input').fill('25');

    await page.getByTestId('xfer-page-transport-unary').click();
    await page.getByTestId('xfer-page-conflict-rename').click();

    await page.getByTestId('xfer-page-advanced-toggle').click();
    await expect(page.getByTestId('xfer-page-advanced-body')).toBeVisible();
    await page.getByTestId('xfer-page-staging-target').click();
    await page.getByTestId('xfer-page-verify-per-chunk').click();
    await page.getByTestId('xfer-page-preserve-mtime').click();
    const lastPrefSaved = page.waitForResponse(
      (res) =>
        res.url().includes(`/api/sites/${createdSiteId}/preferences`) &&
        res.request().method() === 'PUT' &&
        res.ok()
    );
    await page.getByTestId('xfer-page-persist-restart').click();
    await lastPrefSaved;

    await expect(page.getByTestId('xfer-active-config-badge')).toContainText('16 KiB~48 KiB');
    await expect(page.getByTestId('xfer-active-config-badge')).toContainText('Unary');

    // 2. Reload and confirm SQLite-backed site transfer profile persists
    await page.reload();
    await expect(page.getByTestId('file-transfers-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('xfer-active-config-badge')).toContainText('16 KiB~48 KiB');
    await page.getByTestId('xfer-settings-toggle').click();
    await expect(page.getByTestId('xfer-page-site-scope-switch')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('xfer-page-min-chunk-input')).toHaveValue('16');
    await expect(page.getByTestId('xfer-page-max-chunk-input')).toHaveValue('48');
    await assertVisibleBadgesUnclipped(page, 'transfers settings panel');
    await page.getByTestId('xfer-settings-toggle').click();

    // 3. Upload 80 KiB file with random chunks + jitter + per-chunk MD5 + target_dir staging
    const payloadName = 'tier_enhanced_payload.bin';
    const renamedName = 'tier_enhanced_payload_1.bin';
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-tier123-'));
    const tmpFile = path.join(tmpDir, payloadName);
    const payloadBuf = crypto.randomBytes(80 * 1024);
    const payloadSha = crypto.createHash('sha256').update(payloadBuf).digest('hex');
    fs.writeFileSync(tmpFile, payloadBuf);

    try {
      await page.getByTestId('xfer-new-upload-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeVisible();
      await page.getByTestId('xfer-upload-dir-input').fill(sandboxDir);
      await page.getByTestId('xfer-upload-file-input').setInputFiles(tmpFile);
      await expect(page.getByTestId('xfer-upload-est-chunks')).toContainText('2');
      await expect(page.getByTestId('xfer-upload-est-chunks')).toContainText('5');
      await page.getByTestId('xfer-upload-submit-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeHidden({ timeout: 10_000 });

      const firstRow = page.getByTestId(`xfer-row-${payloadName}`).first();
      await expect(firstRow).toBeVisible({ timeout: 15_000 });
      await expect(firstRow).toContainText('Completed', { timeout: 20_000 });
      await expect(firstRow).toContainText('16 KiB~48 KiB');

      const diskFirst = fs.readFileSync(path.join(sandboxDir, payloadName));
      expect(crypto.createHash('sha256').update(diskFirst).digest('hex')).toBe(payloadSha);

      // 4. Upload same file again under conflictPolicy=rename: auto-renames without conflict modal
      await page.getByTestId('xfer-new-upload-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeVisible();
      await page.getByTestId('xfer-upload-dir-input').fill(sandboxDir);
      await page.getByTestId('xfer-upload-file-input').setInputFiles(tmpFile);
      await page.getByTestId('xfer-upload-submit-btn').click();
      await expect(page.getByTestId('xfer-upload-modal')).toBeHidden({ timeout: 10_000 });
      await expect(page.getByTestId('xfer-overwrite-modal')).toHaveCount(0);

      const renamedRow = page.getByTestId(`xfer-row-${renamedName}`).first();
      await expect(renamedRow).toBeVisible({ timeout: 15_000 });
      await expect(renamedRow).toContainText('Completed', { timeout: 20_000 });
      const diskRenamed = fs.readFileSync(path.join(sandboxDir, renamedName));
      expect(crypto.createHash('sha256').update(diskRenamed).digest('hex')).toBe(payloadSha);

      // 5. Expand detail row and verify policy badges + chunk telemetry table
      await firstRow.locator('[data-testid^="xfer-expand-"]').click();
      const chunksTable = page.locator('[data-testid^="xfer-chunks-table-"]').first();
      await expect(chunksTable).toBeVisible({ timeout: 10_000 });
      const chunkRows = chunksTable.locator('tbody tr');
      expect(await chunkRows.count()).toBeGreaterThanOrEqual(2);
      await expect(chunksTable).toContainText('ok');

      const policyTags = page.locator('[data-testid^="xfer-policy-tags-"]').first();
      await expect(policyTags).toContainText('Per-Chunk MD5');
      await expect(policyTags).toContainText('target_dir');
      await expect(policyTags).toContainText('Preserve Mtime');
      await assertVisibleBadgesUnclipped(page, 'transfers chunk telemetry detail');
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }

    // Restore site-scope toggle off so global default state remains clean
    await page.getByTestId('xfer-settings-toggle').click();
    const resetScope = page.waitForResponse(
      (res) =>
        res.url().includes(`/api/sites/${createdSiteId}/preferences`) &&
        res.request().method() === 'PUT' &&
        res.ok()
    );
    await page.getByTestId('xfer-page-site-scope-switch').click();
    await resetScope;

    expect(consoleErrors).toEqual([]);
  });
});
