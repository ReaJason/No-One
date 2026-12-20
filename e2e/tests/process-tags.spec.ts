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
import { assertVisibleBadgesUnclipped } from './helpers/badgeAssertions';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

test.describe('Process Recognition Presets & ProcNet Fingerprinting E2E', () => {
  let server: HeadlessServerHandle;
  let nodeProc: ChildProcess | null = null;
  let nodeTmpDir = '';

  test.beforeAll(async () => {
    server = await startHeadlessServer('noone-proc-tags-');
    nodeTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-proc-tags-node-'));
  });

  test.afterAll(async () => {
    await stopChildProcess(nodeProc);
    if (nodeTmpDir) fs.rmSync(nodeTmpDir, { recursive: true, force: true });
    if (server) await server.stop();
  });

  test('settings presets, live signature/heuristic tester, category filters, and live ProcNetView correlation', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    // 1. Verify Settings -> Process Tags upgraded presets, live tester, and category/search filters
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=process_tags`);
    await expect(page.getByTestId('settings-pane-process_tags')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('settings-pane-process_tags')).toContainText('14/14');

    // Live tester: Alibaba Cloud HIDS -> rule + fingerprint
    await page.getByTestId('proc-tags-tester-input').fill('/usr/local/aegis/AliYunDun');
    await expect(page.getByTestId('proc-tags-tester-result')).toContainText('HIDS / EDR');
    await expect(page.getByTestId('proc-tags-tester-fingerprint')).toContainText('Alibaba Cloud');

    // Live tester: Palo Alto Cortex XDR -> rule + fingerprint
    await page.getByTestId('proc-tags-tester-input').fill('cyserver.exe');
    await expect(page.getByTestId('proc-tags-tester-result')).toContainText('HIDS / EDR');
    await expect(page.getByTestId('proc-tags-tester-fingerprint')).toContainText(
      'Palo Alto Cortex XDR'
    );

    // Live tester: Burp Suite command keyword + Java software fingerprint (no language tag preset)
    await page
      .getByTestId('proc-tags-tester-input')
      .fill('java -Xmx2g -jar /opt/tools/burpsuite_pro.jar');
    await expect(page.getByTestId('proc-tags-tester-result')).toContainText('Security Tools');
    await expect(page.getByTestId('proc-tags-tester-result')).not.toContainText('Java');
    await expect(page.getByTestId('proc-tags-tester-fingerprint')).toContainText('Burp Suite');

    // Live tester: Typosquatted svch0st.exe -> heuristic alert
    await page.getByTestId('proc-tags-tester-input').fill('svch0st.exe');
    await expect(page.getByTestId('proc-tags-tester-fingerprint')).toContainText('svchost');
    await assertVisibleBadgesUnclipped(page, 'settings-process-tags');

    // Category filter & search
    await page.getByTestId('proc-tags-cat-filter-service').click();
    await expect(page.getByTestId('proc-tag-rule-builtin-database')).toBeVisible();
    await expect(page.getByTestId('proc-tag-rule-builtin-web')).toBeVisible();
    await expect(page.getByTestId('proc-tag-rule-builtin-hids')).toHaveCount(0);
    await page.getByTestId('proc-tags-cat-filter-all').click();
    await expect(page.getByTestId('proc-tag-rule-builtin-hids')).toBeVisible();

    await page.getByTestId('proc-tags-search-input').fill('frpc');
    await expect(page.getByTestId('proc-tag-rule-builtin-tunnel')).toBeVisible();
    await expect(page.getByTestId('proc-tag-rule-builtin-hids')).toHaveCount(0);
    await page.getByTestId('proc-tags-search-input').fill('');

    // Add custom danger rules for the live Node.js process flag
    const customMarkerLabels = ['Custom Marker', 'Marker 2', 'Marker 3', 'Marker 4'];
    for (const label of customMarkerLabels) {
      await page.getByTestId('proc-tags-add-btn').click();
      await page.getByTestId('proc-tags-input-label').fill(label);
      await page.getByTestId('proc-tags-input-pattern').fill('e2e-proc-tag-marker');
      await page.getByTestId('proc-tags-tone-danger').click();
      await page.getByTestId('proc-tags-save-btn').click();
      await expect(page.getByTestId('settings-pane-process_tags')).toContainText(label);
    }

    // 2. Spin up a real local Node.js site via Generator + CreateSiteModal and inspect ProcNetView end-to-end
    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');

    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const previewRes = await previewPromise;
    expect(previewRes.ok()).toBeTruthy();
    const previewBody = (await previewRes.json()) as { script: { content: string } };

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
    nodeProc = spawn(process.execPath, [srvPath, '--e2e-proc-tag-marker'], { stdio: 'pipe' });
    await waitForHTTPReady(nodeEndpoint);
    const targetPid = nodeProc.pid!;

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('ProcTags Live Node');
    await page.getByTestId('create-site-endpoint').fill(nodeEndpoint);
    await page.getByTestId('create-site-test-btn').click();
    await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createRes = await createPromise;
    expect(createRes.status()).toBe(201);
    const siteId: string = (await createRes.json()).site.id;

    // Open ProcNetView directly for the live site
    await page.goto(`${server.baseURL}/sites/${siteId}?tab=procnet`);
    await expect(page.getByTestId('procnet-view')).toBeVisible({ timeout: 15_000 });

    const targetProcRow = page.getByTestId(`procnet-proc-row-${targetPid}`);
    await expect(targetProcRow).toBeVisible({ timeout: 15_000 });

    const tagFilterBar = page.getByTestId('procnet-tag-filter-bar');
    for (const label of customMarkerLabels) {
      await expect(tagFilterBar).toContainText(label);
    }
    await expect(page.getByTestId('procnet-tag-more-btn')).toHaveCount(0);

    // Custom danger tag and built-in Node.js software fingerprint appear without language tag preset
    await expect(page.getByTestId(`procnet-proc-tag-${targetPid}-builtin-nodejs`)).toHaveCount(0);
    await expect(targetProcRow).toHaveAttribute('data-tagged', 'danger');
    await expect(targetProcRow).toContainText('Custom Marker');
    await expect(page.getByTestId(`procnet-proc-software-${targetPid}`)).toContainText('Node.js');

    // Selecting the target process opens the detail card with software fingerprint details
    await targetProcRow.click();
    await expect(page.getByTestId('procnet-selected-fingerprint')).toBeVisible();
    await expect(page.getByTestId('procnet-selected-fingerprint')).toContainText('Node.js');
    await assertVisibleBadgesUnclipped(page, 'procnet-live-split');

    // Host recognition summary card renders and expands when key findings exist
    const hostProfile = page.getByTestId('procnet-host-profile');
    if (await hostProfile.isVisible()) {
      const toggleBtn = page.getByTestId('procnet-profile-toggle-btn');
      if (await toggleBtn.isVisible()) {
        await toggleBtn.click();
        await expect(page.getByTestId('procnet-profile-details')).toBeVisible();
      }
    }

    expect(consoleErrors).toEqual([]);
  });
});
