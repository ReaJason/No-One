import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  allocateFreePort,
  startHeadlessServer,
  stopChildProcess,
  waitForHTTPReady,
  type HeadlessServerHandle,
} from './helpers/server';
import { selectWizardRuntime, wizardNext } from './helpers/siteWizard';

test.describe('UI States & Regression Guards E2E (Isolated Workspace)', () => {
  let server: HeadlessServerHandle;
  let nodeProc: ChildProcess | null = null;
  let nodeTmpDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-ui-states-');
    nodeTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-ui-states-node-'));
  });

  test.afterEach(async () => {
    await stopChildProcess(nodeProc);
    nodeProc = null;
    if (nodeTmpDir) {
      fs.rmSync(nodeTmpDir, { recursive: true, force: true });
      nodeTmpDir = '';
    }
    if (server) {
      await server.stop();
    }
  });

  test('MCP empty CTA opens wizard, Step 2 shows visible blocked reason, and Home KPI excludes archived sites from active denominator', async ({
    page,
  }) => {
    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

    // 1. MCP empty state CTA jumps to Home and opens CreateSiteWizardModal
    await page.getByTestId('nav-mcp').click();
    await expect(page.getByTestId('mcp-empty-sites')).toBeVisible();
    await page.getByTestId('mcp-empty-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();

    // 2. Wizard Step 2 displays visible inline blocked reason bound via aria-describedby before script generation
    await selectWizardRuntime(page, 'php');
    await page.getByTestId('create-site-name').fill('Active Site A');
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
    await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
    await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();
    await expect(page.getByTestId('wizard-blocked-reason')).toBeVisible();
    await expect(page.getByTestId('wizard-next-btn')).toHaveAttribute(
      'aria-describedby',
      'wizard-blocked-reason'
    );

    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('wizard-next-btn')).toBeEnabled({ timeout: 15_000 });
    await expect(page.getByTestId('wizard-blocked-reason')).toHaveCount(0);

    // Save Site A as pending_deploy
    await wizardNext(page);
    await wizardNext(page);
    const createA = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const resA = await createA;
    expect(resA.status()).toBe(201);

    // Create Site B and archive it via row actions menu
    await page.getByTestId('open-create-site-btn').click();
    await selectWizardRuntime(page, 'php');
    await page.getByTestId('create-site-name').fill('Archived Site B');
    await wizardNext(page);
    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('wizard-next-btn')).toBeEnabled({ timeout: 15_000 });
    await wizardNext(page);
    await wizardNext(page);
    const createB = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const resB = await createB;
    expect(resB.status()).toBe(201);
    const siteBId = ((await resB.json()) as { site: { id: string } }).site.id;

    await page.getByTestId(`site-actions-menu-${siteBId}`).click();
    const archivePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteBId}/archive`) && r.request().method() === 'POST'
    );
    await page.getByTestId(`archive-site-${siteBId}`).click();
    expect((await archivePromise).ok()).toBeTruthy();

    // 3. Home KPI reports 1 active site (excluding archived site) and displays archived count explicitly
    const kpiCard = page.getByTestId('home-kpi-sites');
    await expect(kpiCard).toContainText('1 archived');
    await expect(kpiCard.locator('span.text-2xl')).toHaveText('1');
  });

  test('DiagnosticsView shows inline history error with retry and FileManagerView adapts to compact viewport height', async ({
    page,
  }) => {
    await page.goto(server.baseURL);
    await page.getByTestId('open-create-site-btn').click();
    await selectWizardRuntime(page, 'nodejs');
    await page.getByTestId('create-site-name').fill('Compact Workbench Node');
    await wizardNext(page);

    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const previewBody = (await (await previewPromise).json()) as { script: { content: string } };

    const mwPath = path.join(nodeTmpDir, 'noone-middleware.js');
    fs.writeFileSync(mwPath, previewBody.script.content, 'utf8');
    const nodePort = await allocateFreePort();
    const nodeEndpoint = `http://127.0.0.1:${nodePort}/`;
    const srvPath = path.join(nodeTmpDir, 'server.js');
    fs.writeFileSync(
      srvPath,
      `const http = require('node:http');
const mw = require(${JSON.stringify(mwPath)});
http.createServer((req, res) => mw(req, res, () => {
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');
})).listen(${nodePort}, '127.0.0.1');
`,
      'utf8'
    );
    nodeProc = spawn(process.execPath, [srvPath], { stdio: 'pipe' });
    await waitForHTTPReady(nodeEndpoint);

    await wizardNext(page);
    await page.getByTestId('create-site-endpoint').fill(nodeEndpoint);
    await page.getByTestId('create-site-test-btn').click();
    await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });
    await wizardNext(page);

    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const siteId = ((await (await createPromise).json()) as { site: { id: string } }).site.id;

    // 1. Fail snapshot history list once -> inline error + retry button recovers cleanly
    let failSnapshotsOnce = true;
    await page.route(`**/api/sites/${siteId}/snapshots`, async (route) => {
      if (failSnapshotsOnce && route.request().method() === 'GET') {
        failSnapshotsOnce = false;
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ error_code: 'internal_error', error: 'simulated snapshot list failure' }),
        });
        return;
      }
      await route.continue();
    });

    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diag-history-error')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('diag-history-retry-btn').click();
    await expect(page.getByTestId('diag-history-error')).toHaveCount(0);
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible({ timeout: 15_000 });

    // 2. Compact viewport height (520px): FileManagerView fits within viewport without 540px overflow
    await page.setViewportSize({ width: 1024, height: 520 });
    await page.getByTestId('site-nav-files').click();
    const workbench = page.getByTestId('fs-workbench');
    await expect(workbench).toBeVisible({ timeout: 15_000 });
    const box = await workbench.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.height).toBeGreaterThan(200);
    expect(box!.y + box!.height).toBeLessThanOrEqual(525);
  });
});
