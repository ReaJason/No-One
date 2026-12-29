import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { startInProcessNodeTarget, type InProcessNodeTarget } from './helpers/nodeMiddleware';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

function verifyZip(
  zipPath: string,
  password: string
): { names: string[]; content: string; encrypted: boolean } {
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
  let nodeTarget: InProcessNodeTarget;
  let rootDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-plugin-archive-system-');
    nodeTarget = await startInProcessNodeTarget({ pathname: '/nnep' });
    rootDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-archive-plugin-e2e-'));
    fs.mkdirSync(path.join(rootDir, 'dir', 'sub'), { recursive: true });
    fs.writeFileSync(path.join(rootDir, 'a.txt'), 'alpha payload for archive system\n');
    fs.writeFileSync(path.join(rootDir, 'dir', 'sub', 'b.bin'), Buffer.alloc(2048, 7));
  });

  test.afterEach(async () => {
    await nodeTarget.stop();
    if (rootDir) fs.rmSync(rootDir, { recursive: true, force: true });
    if (server) await server.stop();
  });

  test('archive.pack is a schema-driven extension, emits live and persisted run logs, and creates password-protected multi-path archives', async ({
    page,
  }) => {
    const endpoint = nodeTarget.url;

    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const preview = await previewPromise;
    expect(preview.ok()).toBeTruthy();
    nodeTarget.setMiddlewareFromCode((await preview.json()).script.content);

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
    await expect(page.getByTestId('plugins-cache-watermark')).toBeVisible();
    // archive.pack is deduplicated from PluginsView (owned by File Manager), while net.http_download remains.
    await expect(page.getByTestId('extension-plugin-archive.pack')).toHaveCount(0);
    await expect(page.getByTestId('extension-plugin-net.http_download')).toBeVisible();
    await page.getByTestId('extension-plugin-net.http_download').click();
    await expect(page.getByTestId('httpdl-panel')).toBeVisible();

    const archivePath = path.join(rootDir, 'protected-bundle.zip');
    const password = 'p@ss-密码';
    const client = await createSessionClient(server.baseURL);
    const listPluginsRes = await client.json<{
      builtins: Array<{ plugin_id: string; args_schema?: Array<{ key: string }> }>;
    }>('GET', `/api/sites/${createdSiteId}/plugins`);
    expect(listPluginsRes.ok).toBe(true);
    const archiveBuiltin = listPluginsRes.data.builtins.find((b) => b.plugin_id === 'archive.pack');
    expect(archiveBuiltin?.args_schema?.some((f) => f.key === 'password')).toBe(true);

    const packRes = await client.json<{ logs?: Array<{ stage: string }> }>(
      'POST',
      `/api/sites/${createdSiteId}/plugins/exec`,
      {
        builtin_id: 'archive.pack',
        args: {
          action: 'compress',
          paths: `${rootDir}/a.txt\n${rootDir}/dir`,
          output: archivePath,
          level: '9',
          password,
        },
      }
    );
    expect(packRes.ok).toBe(true);
    expect((packRes.data.logs ?? []).length).toBeGreaterThanOrEqual(4);

    // The encrypted archive is real ZipCrypto readable by Python's zipfile with the password.
    const zipCheck = verifyZip(archivePath, password);
    expect(zipCheck.encrypted).toBe(true);
    expect(zipCheck.content).toBe('alpha payload for archive system\n');
    expect(zipCheck.names).toContain('a.txt');
    expect(zipCheck.names).toContain('dir/sub/b.bin');

    const workbenchExtractDir = path.join(rootDir, 'workbench-extracted');
    const extractRes = await client.json('POST', `/api/sites/${createdSiteId}/plugins/exec`, {
      builtin_id: 'archive.pack',
      args: {
        action: 'extract',
        archive: archivePath,
        output: workbenchExtractDir,
        password,
      },
    });
    expect(extractRes.ok).toBe(true);
    expect(fs.readFileSync(path.join(workbenchExtractDir, 'a.txt'), 'utf8')).toBe(
      'alpha payload for archive system\n'
    );

    // Persisted plugin action history retains archive.pack run logs under "All" scope.
    await page.reload();
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('plugins-history-scope-all').click();
    const historyEntry = page.getByTestId('plugins-history-entry').first();
    await expect(historyEntry).toBeVisible({ timeout: 15_000 });
    await historyEntry.getByTestId('plugins-history-toggle').click();
    await expect(page.getByTestId('plugins-history-details')).toContainText('Run Log');
    await expect(
      page.getByTestId('plugins-history-details').getByTestId('plugin-run-log-panel')
    ).toBeVisible();

    // File Manager: select multiple files/folders, get local cycle preflight, password + level fields.
    await page.goto(`${server.baseURL}/sites/${createdSiteId}?tab=files`);
    await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('fs-path-input').fill(rootDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-resolved-path')).toContainText(path.basename(rootDir), {
      timeout: 15_000,
    });
    const resolvedRoot = (
      (await page.getByTestId('fs-resolved-path').textContent()) || rootDir
    ).trim();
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
    await page.getByTestId('fs-more-protected-bundle.zip').click();
    await page.getByTestId('fs-inspect-archive-protected-bundle.zip').click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('fs-archive-entry-encrypted').first()).toBeVisible({
      timeout: 15_000,
    });
    const inspectorExtractDir = path.join(resolvedRoot, 'inspector-extracted');
    await page.getByTestId('fs-archive-extract-output').fill(inspectorExtractDir);
    await page.getByTestId('fs-archive-extract-password').fill(password);
    await page.getByTestId('fs-archive-extract-submit').click();
    await expect(page.getByTestId('fs-archive-inspector-modal')).toHaveCount(0, {
      timeout: 20_000,
    });
    expect(fs.readFileSync(path.join(inspectorExtractDir, 'a.txt'), 'utf8')).toBe(
      'alpha payload for archive system\n'
    );
  });
});
