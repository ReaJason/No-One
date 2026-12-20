import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import {
  allocateFreePort,
  flushBrowserTasks,
  startHeadlessServer,
  stopChildProcess,
  waitForHTTPReady,
  type HeadlessServerHandle,
} from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

test.describe('Comprehensive Site Cached Mode & Replay E2E', () => {
  let server: HeadlessServerHandle;
  let nodeProc: ChildProcess | null = null;
  let nodeTmpDir = '';

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-cached-replay-');
    nodeTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-cached-replay-node-'));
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

  test('records every site tool action in SQLite and replays all 7 tabs offline after target goes down', async ({
    page,
    context,
  }) => {
    fs.writeFileSync(
      path.join(nodeTmpDir, 'secret-note.txt'),
      'secret-note-content-xyz-991\nsecond-line-replay\n',
      'utf8'
    );
    fs.writeFileSync(path.join(nodeTmpDir, 'unopened.txt'), 'never-opened-content', 'utf8');

    // 1. Generate a real Node.js middleware in Generator, then pair it via CreateSiteModal
    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');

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
  if (req.url && req.url.startsWith('/replay-echo')) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ replay_marker: 'cached-http-ok-77', path: req.url }));
    return;
  }
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');
})).listen(${nodePort}, '127.0.0.1');
`,
      'utf8'
    );
    nodeProc = spawn(process.execPath, [srvPath], { stdio: 'pipe', cwd: nodeTmpDir });
    await waitForHTTPReady(nodeEndpoint);

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('Replay Target Node');
    await page.getByTestId('create-site-endpoint').fill(nodeEndpoint);
    await page.getByTestId('create-site-test-btn').click();
    await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const siteId = ((await (await createPromise).json()) as { site: { id: string } }).site.id;
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
    await page.getByTestId('nav-home').click();
    const pendingRuntimeCell = page.getByTestId(`site-runtime-${siteId}`);
    await expect(pendingRuntimeCell).toHaveText('Node.js');
    await expect(pendingRuntimeCell.locator('[data-runtime="nodejs"]')).toBeVisible();
    await expect(page.getByTestId(`site-os-${siteId}`)).toHaveText(/Pending probe|待探测/);

    // 2. Enter live site workspace and perform real actions across all 7 tabs
    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible({ timeout: 20_000 });

    // 2a. File Manager: list nodeTmpDir and read secret-note.txt (leave unopened.txt unread)
    await page.getByTestId('site-nav-files').click();
    await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('fs-path-input').fill(nodeTmpDir);
    await page.getByTestId('fs-go-btn').click();
    await expect(page.getByTestId('fs-entry-secret-note.txt')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('fs-name-btn-secret-note.txt').click();
    await expect(page.getByTestId('fs-file-content')).toContainText('secret-note-content-xyz-991');

    // 2b. Terminal: execute real command
    await page.getByTestId('site-nav-terminal').click();
    await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('terminal-cmd-input').fill('echo noone-replay-token-42');
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-transcript')).toContainText('noone-replay-token-42', {
      timeout: 15_000,
    });

    // 2c. Port Scan: scan the running nodePort on 127.0.0.1
    await page.getByTestId('site-nav-portscan').click();
    await expect(page.getByTestId('portscan-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('portscan-include-common').click();
    await page.getByTestId('portscan-ports-input').fill(String(nodePort));
    await page.getByTestId('portscan-start-btn').click();
    await expect(page.getByTestId(`portscan-finding-${nodePort}`)).toBeVisible({ timeout: 15_000 });
    const summaryButtonIds = [
      'portscan-filter-all',
      'portscan-filter-critical',
      'portscan-filter-high',
      'portscan-filter-medium',
      'portscan-filter-info',
    ];
    const summaryBoxes = await Promise.all(
      summaryButtonIds.map((id) => page.getByTestId(id).boundingBox())
    );
    expect(summaryBoxes.map((box) => box?.height)).toEqual([36, 36, 36, 36, 36]);

    // 2d. Process & Ports (auto-collects once on first entry; re-entering uses cached snapshot without re-fetching)
    let procNetLivePosts = 0;
    const onProcNetReq = (req: { url: () => string; method: () => string }) => {
      if (req.method() === 'POST' && req.url().endsWith(`/api/sites/${siteId}/procnet`)) {
        procNetLivePosts += 1;
      }
    };
    page.on('request', onProcNetReq);
    await page.getByTestId('site-nav-procnet').click();
    await expect(page.getByTestId('procnet-view')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('procnet-proc-count')).not.toHaveText('0', { timeout: 20_000 });
    await expect(page.getByTestId('procnet-history-select')).toBeVisible({ timeout: 15_000 });
    expect(procNetLivePosts).toBe(1);

    // Leave procnet and return -> must reuse cached snapshot without a second POST
    await page.getByTestId('site-nav-portscan').click();
    await expect(page.getByTestId('portscan-view')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('site-nav-procnet').click();
    await expect(page.getByTestId('procnet-history-select')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('procnet-proc-count')).not.toHaveText('0');
    await flushBrowserTasks(page);
    expect(procNetLivePosts).toBe(1);
    page.off('request', onProcNetReq);

    // 2e. HTTP Repeater: send request to /replay-echo and verify full JSON response
    await page.getByTestId('site-nav-http-repeater').click();
    await expect(page.getByTestId('http-repeater-view')).toBeVisible({ timeout: 15_000 });
    await page
      .getByTestId('http-repeater-url-input')
      .fill(`http://127.0.0.1:${nodePort}/replay-echo?src=e2e`);
    const historySavedPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${siteId}/http-repeater/history`) &&
        r.request().method() === 'POST'
    );
    await page.getByTestId('http-repeater-send-btn').click();
    await expect(page.getByTestId('http-repeater-view')).toContainText('cached-http-ok-77', {
      timeout: 15_000,
    });
    expect((await historySavedPromise).status()).toBe(201);

    // 2f. Plugins: load snapshot + invoke diag.sys_info so plugin action history is recorded
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('cached-plugin-row-diag.sys_info')).toBeVisible({
      timeout: 15_000,
    });
    const readBuiltinCornerLayout = async (pluginId: string) => {
      const card = page.getByTestId(`builtin-plugin-${pluginId}`);
      const [cardBox, statusBox, actionBox] = await Promise.all([
        card.boundingBox(),
        card.getByText(/^(Staged|Not Loaded)$/).boundingBox(),
        card.getByRole('button', { name: /^(Stage|Unload)$/ }).boundingBox(),
      ]);
      if (!cardBox || !statusBox || !actionBox) {
        throw new Error(`Built-in plugin ${pluginId} status or action is missing`);
      }
      return {
        statusRight: cardBox.x + cardBox.width - statusBox.x - statusBox.width,
        actionRight: cardBox.x + cardBox.width - actionBox.x - actionBox.width,
        statusAboveAction: statusBox.y < actionBox.y,
      };
    };
    const [diagLayout, portScanLayout] = await Promise.all([
      readBuiltinCornerLayout('diag.sys_info'),
      readBuiltinCornerLayout('net.port_scan'),
    ]);
    for (const layout of [diagLayout, portScanLayout]) {
      expect(layout.statusAboveAction).toBe(true);
      expect(Math.abs(layout.statusRight - layout.actionRight)).toBeLessThanOrEqual(1);
    }
    expect(Math.abs(diagLayout.statusRight - portScanLayout.statusRight)).toBeLessThanOrEqual(1);
    await page.getByTestId('invoke-plugin-diag.sys_info').click();
    await expect(page.getByTestId('invoke-plugin-modal')).toBeVisible();
    const pluginExecPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${siteId}/plugins/exec`) && r.request().method() === 'POST'
    );
    await page.getByTestId('invoke-plugin-submit').click();
    expect((await pluginExecPromise).ok()).toBeTruthy();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('plugins-action-history')).toContainText('diag.sys_info', {
      timeout: 15_000,
    });
    const onlinePluginHistory = page.getByTestId('plugins-action-history');
    await expect(onlinePluginHistory.getByTestId('plugins-history-details')).toHaveCount(0);
    await onlinePluginHistory.getByTestId('plugins-history-toggle').first().click();
    const onlineHistoryDetails = onlinePluginHistory.getByTestId('plugins-history-details');
    await expect(onlineHistoryDetails).toBeVisible();
    await expect(onlineHistoryDetails).toContainText('"scope": "handshake"');
    await expect(onlineHistoryDetails).toContainText('"result"');
    await onlinePluginHistory.getByTestId('plugins-history-toggle').first().click();
    await expect(onlinePluginHistory.getByTestId('plugins-history-details')).toHaveCount(0);

    // 3. Shut down the target server so the site is completely unreachable!
    await stopChildProcess(nodeProc);
    nodeProc = null;

    // 4. Open a fresh browser page with cleared localStorage to prove SQLite-backed replay
    const offlinePage = await context.newPage();
    await offlinePage.goto(server.baseURL);
    const detectedRuntimeCell = offlinePage.getByTestId(`site-runtime-${siteId}`);
    await expect(detectedRuntimeCell).toBeVisible();
    await expect(detectedRuntimeCell.locator('[data-runtime="nodejs"]')).toBeVisible();
    await expect(detectedRuntimeCell).toHaveText(/^Node\.js \d+\.\d+/);
    const detectedOsCell = offlinePage.getByTestId(`site-os-${siteId}`);
    await expect(detectedOsCell).toBeVisible();
    await expect(detectedOsCell).not.toHaveText(/Pending probe|待探测/);
    await expect(detectedOsCell.locator('[data-os-family]')).toBeVisible();
    await expect(detectedOsCell).toContainText(
      process.platform === 'darwin'
        ? /Darwin|macOS/
        : process.platform === 'win32'
          ? /Windows/
          : /Linux/
    );
    await offlinePage.evaluate(() => localStorage.clear());

    // Navigate to the dead site -> Connection Gate fails -> click Enter Cached Mode
    await offlinePage.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(offlinePage.getByTestId('site-connect-failed')).toBeVisible({ timeout: 20_000 });
    await offlinePage.getByTestId('enter-cached-mode-btn').click();
    await expect(offlinePage.getByTestId('cached-mode-banner')).toBeVisible();

    // Verify all cached counts appear on sidebar tabs
    await expect(offlinePage.getByTestId('site-nav-diag-count')).toHaveText('1');
    await expect(offlinePage.getByTestId('site-nav-terminal-cache-count')).toBeVisible();
    await expect(offlinePage.getByTestId('site-nav-portscan-cache-count')).toBeVisible();
    await expect(offlinePage.getByTestId('site-nav-procnet-cache-count')).toBeVisible();
    await expect(offlinePage.getByTestId('site-nav-repeater-cache-count')).toBeVisible();
    await expect(offlinePage.getByTestId('site-nav-plugins-cache-count')).toBeVisible();

    // 4a. Diagnostics replay
    await expect(offlinePage.getByTestId('snapshot-detail-panel')).toBeVisible();
    await expect(offlinePage.getByTestId('collect-snapshot-btn')).toBeDisabled();

    // 4b. File Manager replay (cached dir + cached file content + uncached file disabled)
    await offlinePage.getByTestId('site-nav-files').click();
    await expect(offlinePage.getByTestId('fs-cached-notice')).toBeVisible({ timeout: 15_000 });
    await expect(offlinePage.getByTestId('fs-entry-secret-note.txt')).toBeVisible({
      timeout: 15_000,
    });
    await expect(offlinePage.getByTestId('fs-view-secret-note.txt')).toBeEnabled();
    await expect(offlinePage.getByTestId('fs-view-unopened.txt')).toBeDisabled();
    await offlinePage.getByTestId('fs-view-secret-note.txt').click();
    await expect(offlinePage.getByTestId('fs-viewer-cached-banner')).toBeVisible();
    await expect(offlinePage.getByTestId('fs-file-content')).toContainText(
      'secret-note-content-xyz-991'
    );

    // 4c. Terminal replay
    await offlinePage.getByTestId('site-nav-terminal').click();
    await expect(offlinePage.getByTestId('terminal-cached-notice')).toBeVisible({
      timeout: 15_000,
    });
    await expect(offlinePage.getByTestId('terminal-transcript')).toContainText(
      'noone-replay-token-42'
    );
    await expect(offlinePage.getByTestId('terminal-cmd-input')).toBeDisabled();
    await expect(offlinePage.getByTestId('terminal-run-btn')).toBeDisabled();

    // 4d. Port Scan replay
    await offlinePage.getByTestId('site-nav-portscan').click();
    await expect(offlinePage.getByTestId('portscan-history-select')).toBeVisible({
      timeout: 15_000,
    });
    await expect(offlinePage.getByTestId(`portscan-finding-${nodePort}`)).toBeVisible();
    await expect(offlinePage.getByTestId('portscan-start-btn')).toBeDisabled();

    // 4e. Process & Ports replay
    await offlinePage.getByTestId('site-nav-procnet').click();
    await expect(offlinePage.getByTestId('procnet-history-select')).toBeVisible({
      timeout: 15_000,
    });
    await expect(offlinePage.getByTestId('procnet-proc-count')).not.toHaveText('0');
    await expect(offlinePage.getByTestId('procnet-refresh-all-btn')).toBeDisabled();

    // 4f. HTTP Repeater full request + full response replay
    await offlinePage.getByTestId('site-nav-http-repeater').click();
    await expect(offlinePage.getByTestId('http-repeater-cached-badge')).toBeVisible({
      timeout: 15_000,
    });
    await expect(offlinePage.getByTestId('http-repeater-view')).toContainText('cached-http-ok-77');
    await expect(offlinePage.getByTestId('http-repeater-send-btn')).toBeDisabled();

    // 4g. Plugins snapshot + action history replay
    await offlinePage.getByTestId('site-nav-plugins').click();
    await expect(offlinePage.getByTestId('plugins-cached-notice')).toBeVisible({ timeout: 15_000 });
    await expect(offlinePage.getByTestId('cached-plugin-row-diag.sys_info')).toBeVisible();
    await expect(offlinePage.getByTestId('plugins-action-history')).toContainText('diag.sys_info');
    const offlinePluginHistory = offlinePage.getByTestId('plugins-action-history');
    await expect(offlinePluginHistory.getByTestId('plugins-history-details')).toHaveCount(0);
    await offlinePluginHistory.getByTestId('plugins-history-toggle').first().click();
    const offlineHistoryDetails = offlinePluginHistory.getByTestId('plugins-history-details');
    await expect(offlineHistoryDetails).toBeVisible();
    await expect(offlineHistoryDetails).toContainText('"scope": "handshake"');
    await expect(offlineHistoryDetails).toContainText('"result"');
    await expect(offlinePage.getByTestId('invoke-plugin-diag.sys_info')).toBeDisabled();
    await offlinePage.close();

    // 5. Verify direct "Open in Cached Mode" from Sites table skips live probe completely
    await page.goto(server.baseURL);
    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const [directCachedPage] = await Promise.all([
      context.waitForEvent('page'),
      page.getByTestId(`open-cached-site-${siteId}`).click(),
    ]);
    await directCachedPage.waitForLoadState('domcontentloaded');
    await expect(directCachedPage.getByTestId('cached-mode-banner')).toBeVisible({
      timeout: 15_000,
    });
    await expect(directCachedPage.getByTestId('site-connect-gate')).toHaveCount(0);
    await expect(directCachedPage.getByTestId('snapshot-detail-panel')).toBeVisible();
    await directCachedPage.close();
  });
});
