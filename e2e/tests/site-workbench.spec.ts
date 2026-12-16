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

test.describe('Site Workbench E2E: Terminal, Plugins, and Session Preservation', () => {
  let server: HeadlessServerHandle;
  let nodeProc: ChildProcess | null = null;
  let nodeTmpDir = '';
  let nodeEndpoint = '';

  test.beforeAll(async () => {
    server = await startHeadlessServer('noone-workbench-');
    nodeTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-workbench-node-'));
  });

  test.afterAll(async () => {
    await stopChildProcess(nodeProc);
    if (nodeTmpDir) fs.rmSync(nodeTmpDir, { recursive: true, force: true });
    if (server) await server.stop();
  });

  test('live Node.js workbench: terminal execution, tab-switch state preservation, WKWebView click recovery, plugins, and hub navigation', async ({
    page,
    context,
    browserName,
  }) => {
    if (browserName === 'chromium') {
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    }
    await page.addInitScript(() => {
      const state = { lastCopied: '' };
      (window as unknown as { __copiedSpy: typeof state }).__copiedSpy = state;
      const origClipboard = navigator.clipboard;
      const writeText = async (text: string) => {
        state.lastCopied = text;
        if (origClipboard?.writeText) {
          try {
            await origClipboard.writeText(text);
          } catch {
            // Headless WebKit may reject native clipboard access without user OS focus
          }
        }
      };
      try {
        Object.defineProperty(navigator, 'clipboard', {
          configurable: true,
          value: {
            writeText,
            readText: async () => state.lastCopied,
          },
        });
      } catch {
        if (origClipboard) {
          origClipboard.writeText = writeText;
        }
      }
    });

    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

    // 1. Create a Node.js site via 4-step wizard, launch real generated middleware, and connect
    await page.getByTestId('open-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await selectWizardRuntime(page, 'nodejs');
    await page.getByTestId('create-site-name').fill('Workbench Node');
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();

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
    nodeEndpoint = `http://127.0.0.1:${nodePort}/`;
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
    const longProcArg = `--e2e-procnet-flag=${'a'.repeat(300)}-tail-marker`;
    nodeProc = spawn(process.execPath, [srvPath, longProcArg], { stdio: 'pipe' });
    await waitForHTTPReady(nodeEndpoint);

    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
    await page.getByTestId('create-site-endpoint').fill(nodeEndpoint);
    await page.getByTestId('create-site-test-btn').click();
    await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createRes = await createPromise;
    expect(createRes.status()).toBe(201);
    const siteId = ((await createRes.json()) as { site: { id: string } }).site.id;

    // 2. Navigate to Site Workspace -> Diagnostics -> Terminal
    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
    await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();

    await page.getByTestId('site-nav-terminal').click();
    await expect(page.getByTestId('terminal-view')).toBeVisible();
    await expect(page.getByTestId('terminal-cmd-input')).toBeFocused();

    await page.getByTestId('terminal-view').getByRole('button', { name: /id & uname/i }).click();
    await expect(page.getByTestId('terminal-transcript')).toContainText('uid=', { timeout: 15_000 });
    await expect(page.getByTestId('terminal-entry')).toHaveCount(1);

    // Inverted WKWebView sequence (mouseup before mousedown without click) triggers preset on first tap
    await page.evaluate(() => {
      const btn = Array.from(document.querySelectorAll('[data-testid="terminal-view"] button')).find((b) =>
        /df -h/i.test(b.textContent || '')
      );
      if (!btn) throw new Error('df -h preset button not found');
      btn.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, cancelable: true, button: 0 }));
      btn.dispatchEvent(new MouseEvent('mouseup', { bubbles: true, cancelable: true, button: 0, detail: 0 }));
      btn.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, cancelable: true, button: 0 }));
      btn.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0, detail: 1 }));
    });
    await expect(page.getByTestId('terminal-entry')).toHaveCount(2);

    // Overflowing terminal output must scroll inside terminal-transcript without scrolling the document
    for (let i = 1; i <= 3; i++) {
      await page.getByTestId('terminal-cmd-input').fill(`node -e "for(let i=0;i<40;i++)console.log('burst-${i}-'+i)"`);
      await page.getByTestId('terminal-run-btn').click();
      await expect(page.getByTestId('terminal-entry')).toHaveCount(2 + i, { timeout: 15_000 });
    }
    const scrollMetrics = await page.evaluate(() => {
      const doc = document.documentElement;
      const transcript = document.querySelector('[data-testid="terminal-transcript"]');
      const prompt = document.querySelector('[data-testid="terminal-cmd-input"]');
      if (!transcript || !prompt) throw new Error('terminal elements not found');
      const promptRect = prompt.getBoundingClientRect();
      return {
        docScrollHeight: doc.scrollHeight,
        viewportHeight: window.innerHeight,
        transcriptScrollHeight: transcript.scrollHeight,
        transcriptClientHeight: transcript.clientHeight,
        promptBottom: promptRect.bottom,
      };
    });
    expect(scrollMetrics.docScrollHeight).toBeLessThanOrEqual(scrollMetrics.viewportHeight);
    expect(scrollMetrics.transcriptScrollHeight).toBeGreaterThan(scrollMetrics.transcriptClientHeight);
    expect(scrollMetrics.promptBottom).toBeLessThanOrEqual(scrollMetrics.viewportHeight);

    // 3. Switch to Plugins and back to Terminal -> transcript entries are preserved (P0-3)
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible();
    await expect(page.getByTestId('plugins-view')).toContainText('cmd.exec');
    await expect(page.getByTestId('plugins-view')).toContainText('net.port_scan');
    await expect(page.getByTestId('plugins-view')).toContainText('sys.proc_net');
    await expect(page.getByTestId('plugins-view')).toContainText('node16-universal');
    await expect(page.getByTestId('plugins-view')).toContainText('node20-unix');
    await expect(page.getByTestId('plugins-view')).toContainText('node20-universal');

    await page.getByTestId('site-nav-terminal').click();
    await expect(page.getByTestId('terminal-view')).toBeVisible();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(5);

    // 3b. Risk Port Scan: scan live open target port and guaranteed-closed port via net.port_scan
    const closedPort = await allocateFreePort();
    await page.getByTestId('site-nav-portscan').click();
    await expect(page.getByTestId('portscan-form')).toBeVisible();
    await page.getByTestId('portscan-ip-input').fill('127.0.0.1');
    await page.getByTestId('portscan-include-common').click();
    await page.getByTestId('portscan-ports-input').fill(`${nodePort}, ${closedPort}`);
    await page.getByTestId('portscan-start-btn').click();
    await expect(page.getByTestId('portscan-results')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('portscan-open-count')).toHaveText('1');
    await expect(page.getByTestId(`portscan-finding-${nodePort}`)).toBeVisible();
    await expect(page.getByTestId(`portscan-finding-${closedPort}`)).toHaveCount(0);

    // 3c. Process & Port Correlation: entering sidebar auto-scans, renders independent panels, and links bidirectionally by PID
    const targetPid = nodeProc?.pid;
    expect(targetPid).toBeTruthy();
    const procNetPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/procnet`) && r.request().method() === 'POST'
    );
    await page.getByTestId('site-nav-procnet').click();
    const procNetRes = await procNetPromise;
    expect(procNetRes.ok()).toBeTruthy();
    await expect(page.getByTestId('procnet-view')).toBeVisible();
    await expect(page.getByTestId('procnet-proc-panel')).toBeVisible();
    await expect(page.getByTestId('procnet-port-panel')).toBeVisible();

    const targetProcRow = page.getByTestId(`procnet-proc-row-${targetPid}`);
    const targetPortRow = page.getByTestId(`procnet-port-row-${nodePort}-${targetPid}`).first();
    await expect(targetProcRow).toBeVisible({ timeout: 15_000 });
    await expect(targetPortRow).toBeVisible({ timeout: 15_000 });

    // Inline copy button copies full command line (>256 bytes) without toggling row selection
    await page.getByTestId(`procnet-copy-cmd-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'false');
    const inlineCopied = await page.evaluate(
      () => (window as unknown as { __copiedSpy: { lastCopied: string } }).__copiedSpy.lastCopied
    );
    expect(inlineCopied).toContain(srvPath);
    expect(inlineCopied).toContain(longProcArg);

    // Process -> Port link highlights matching port row(s) and opens selected process command card
    await page.getByTestId(`procnet-proc-link-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'true');
    await expect(targetPortRow).toHaveAttribute('data-selected', 'true');
    await expect(page.getByTestId('procnet-selected-proc-card')).toBeVisible();
    await expect(page.getByTestId('procnet-selected-command')).toContainText(longProcArg);

    await page.evaluate(() => {
      (window as unknown as { __copiedSpy: { lastCopied: string } }).__copiedSpy.lastCopied = '';
    });
    await page.getByTestId('procnet-selected-copy-cmd-btn').click();
    const detailCopied = await page.evaluate(
      () => (window as unknown as { __copiedSpy: { lastCopied: string } }).__copiedSpy.lastCopied
    );
    expect(detailCopied).toContain(srvPath);
    expect(detailCopied).toContain(longProcArg);

    // Clear link hides detail card, then Port -> Process link reopens it and highlights matching process row
    await page.getByTestId('procnet-clear-link-btn').click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'false');
    await expect(page.getByTestId('procnet-selected-proc-card')).toHaveCount(0);
    await targetPortRow.getByTestId(`procnet-port-link-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'true');
    await expect(targetPortRow).toHaveAttribute('data-selected', 'true');
    await expect(page.getByTestId('procnet-selected-proc-card')).toBeVisible();
    await expect(page.getByTestId('procnet-selected-command')).toContainText(longProcArg);

    // Independent process refresh keeps port panel intact
    const refreshProcPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/procnet`) && r.request().method() === 'POST'
    );
    await page.getByTestId('procnet-refresh-proc-btn').click();
    const refreshProcRes = await refreshProcPromise;
    expect(refreshProcRes.ok()).toBeTruthy();
    await expect(targetPortRow).toBeVisible();

    // Syncing locale changes from another window updates UI labels without re-collecting procnet data or re-probing the site
    let unexpectedProcNetRequests = 0;
    let unexpectedProbeRequests = 0;
    const onSiteRequest = (req: { url: () => string; method: () => string }) => {
      if (req.method() !== 'POST') return;
      if (req.url().endsWith(`/api/sites/${siteId}/procnet`)) {
        unexpectedProcNetRequests += 1;
      } else if (
        req.url().endsWith(`/api/sites/${siteId}/check`) ||
        req.url().endsWith(`/api/sites/${siteId}/connect`)
      ) {
        unexpectedProbeRequests += 1;
      }
    };
    page.on('request', onSiteRequest);
    const settingsPage = await page.context().newPage();
    try {
      await settingsPage.goto(`${server.baseURL}/?tab=settings`);
      await expect(settingsPage.getByTestId('locale-option-zh')).toBeVisible({ timeout: 15_000 });
      await settingsPage.getByTestId('locale-option-zh').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page.getByTestId('procnet-refresh-all-btn')).toContainText('全部刷新');
      await settingsPage.getByTestId('locale-option-en').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      await expect(page.getByTestId('procnet-refresh-all-btn')).toContainText('Refresh All');
      await page.waitForTimeout(300);
      expect(unexpectedProcNetRequests).toBe(0);
      expect(unexpectedProbeRequests).toBe(0);
    } finally {
      page.off('request', onSiteRequest);
      await settingsPage.close();
    }

    // 3d. Built-in process regex tag highlights Node.js process and supports custom regex rules in Settings
    await expect(page.getByTestId(`procnet-proc-tag-${targetPid}-builtin-nodejs`)).toBeVisible();
    await expect(page.getByTestId('procnet-tag-filter-bar')).toBeVisible();
    await page.getByTestId('procnet-tag-filter-builtin-nodejs').click();
    await expect(targetProcRow).toBeVisible();
    await page.getByTestId('procnet-tag-filter-builtin-nodejs').click();

    // Navigate directly from ProcNetView to Settings -> Process Tags
    await page.getByTestId('procnet-tag-settings-btn').click();
    await expect(page.getByTestId('settings-pane-process_tags')).toBeVisible({ timeout: 15_000 });

    // Live regex tester matches built-in HIDS rule
    await page.getByTestId('proc-tags-tester-input').fill('/usr/local/aegis/AliYunDun');
    await expect(page.getByTestId('proc-tags-tester-result')).toContainText('HIDS / EDR');

    // Add a custom danger rule matching the live target process's command line
    await page.getByTestId('proc-tags-add-btn').click();
    await page.getByTestId('proc-tags-input-label').fill('Custom Target');
    await page.getByTestId('proc-tags-input-pattern').fill('e2e-procnet-flag');
    await page.getByTestId('proc-tags-tone-danger').click();
    await page.getByTestId('proc-tags-save-btn').click();
    await expect(page.getByTestId('settings-pane-process_tags')).toContainText('Custom Target');

    // Re-open site ProcNet view -> custom danger tag highlights the target process row
    await page.goto(`${server.baseURL}/sites/${siteId}?tab=procnet`);
    await expect(page.getByTestId('procnet-view')).toBeVisible({ timeout: 15_000 });
    const reloadedProcRow = page.getByTestId(`procnet-proc-row-${targetPid}`);
    await expect(reloadedProcRow).toBeVisible({ timeout: 15_000 });
    await expect(reloadedProcRow).toHaveAttribute('data-tagged', 'danger');
    await expect(reloadedProcRow).toContainText('Custom Target');

    // 4. Control Hub navigation returns to Home
    await page.getByTestId('focus-main-window-btn').click();
    await page.waitForURL(`${server.baseURL}/`);
    await expect(page.getByTestId('home-view')).toBeVisible();
  });

  test('native ws:// workbench auto-upgrades to WebSocket and hides stream upgrade/downgrade buttons', async ({
    page,
  }) => {
    const wsTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-workbench-ws-'));
    let wsProc: ChildProcess | null = null;
    try {
      await page.goto(server.baseURL);

      await page.getByTestId('open-create-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await selectWizardRuntime(page, 'nodejs');
      await page.getByTestId('create-site-name').fill('Workbench Native WS');
      await wizardNext(page);
      await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();

      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };

      const mwPath = path.join(wsTmpDir, 'noone-middleware.js');
      fs.writeFileSync(mwPath, previewBody.script.content, 'utf8');

      const wsPort = await allocateFreePort();
      const httpProbeURL = `http://127.0.0.1:${wsPort}/`;
      const wsEndpoint = `ws://127.0.0.1:${wsPort}/`;
      const srvPath = path.join(wsTmpDir, 'server.js');
      fs.writeFileSync(
        srvPath,
        `const http = require('node:http');
const mw = require(${JSON.stringify(mwPath)});
const server = http.createServer((req, res) => mw(req, res, () => {
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');
}));
server.listen(${wsPort}, '127.0.0.1');
`,
        'utf8'
      );
      wsProc = spawn(process.execPath, [srvPath], { stdio: 'pipe' });
      await waitForHTTPReady(httpProbeURL);

      await wizardNext(page);
      await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
      await page.getByTestId('create-site-endpoint').fill(wsEndpoint);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

      await wizardNext(page);
      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createRes = await createPromise;
      expect(createRes.status()).toBe(201);
      const wsSiteId = ((await createRes.json()) as { site: { id: string } }).site.id;

      // Opening the workspace auto-establishes WebSocket transport without manual upgrade.
      await page.goto(`${server.baseURL}/sites/${wsSiteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId(`site-cap-transport-${wsSiteId}`)).toHaveText('WebSocket');
      await expect(page.getByTestId('site-upgrade-transport-btn')).toHaveCount(0);
      await expect(page.getByTestId('site-downgrade-transport-btn')).toHaveCount(0);

      // Verify live terminal execution works directly over the auto-established WebSocket stream.
      await page.getByTestId('site-nav-terminal').click();
      await expect(page.getByTestId('terminal-view')).toBeVisible();
      await page.getByTestId('terminal-view').getByRole('button', { name: /id & uname/i }).click();
      await expect(page.getByTestId('terminal-transcript')).toContainText('uid=', {
        timeout: 15_000,
      });
    } finally {
      await stopChildProcess(wsProc);
      fs.rmSync(wsTmpDir, { recursive: true, force: true });
    }
  });

  test('remembered stream upgrade automatically resumes after server restart and clears on downgrade', async ({
    page,
  }) => {
    const persistWsDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-workbench-stream-pref-'));
    const targetTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-workbench-stream-node-'));
    let persistServer: HeadlessServerHandle | null = null;
    let targetProc: ChildProcess | null = null;
    try {
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(persistServer.baseURL);
      await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

      await page.getByTestId('open-create-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await selectWizardRuntime(page, 'nodejs');
      await page.getByTestId('create-site-name').fill('Persisted Stream Node');
      await wizardNext(page);
      await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();

      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };

      const mwPath = path.join(targetTmpDir, 'noone-middleware.js');
      fs.writeFileSync(mwPath, previewBody.script.content, 'utf8');

      const nodePort = await allocateFreePort();
      const endpoint = `http://127.0.0.1:${nodePort}/`;
      const srvPath = path.join(targetTmpDir, 'server.js');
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
      targetProc = spawn(process.execPath, [srvPath], { stdio: 'pipe' });
      await waitForHTTPReady(endpoint);

      await wizardNext(page);
      await page.getByTestId('create-site-endpoint').fill(endpoint);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

      await wizardNext(page);
      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createRes = await createPromise;
      expect(createRes.status()).toBe(201);
      const siteId = ((await createRes.json()) as { site: { id: string } }).site.id;

      // 1. Initial entry stays on HTTP; manually upgrade to stream.
      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
      await page.getByTestId('site-upgrade-transport-btn').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('WebSocket', {
        timeout: 15_000,
      });
      await expect(page.getByTestId('site-downgrade-transport-btn')).toBeVisible();

      // 2. Restart control-plane server on the same workspace and re-enter the site:
      //    stream transport should automatically resume without manual upgrade.
      await persistServer.stop();
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('WebSocket');
      await expect(page.getByTestId('site-downgrade-transport-btn')).toBeVisible();

      // 3. Downgrade back to HTTP and restart again: site must stay on HTTP on re-entry.
      await page.getByTestId('site-downgrade-transport-btn').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP', {
        timeout: 15_000,
      });
      await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();

      await persistServer.stop();
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
      await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();
    } finally {
      if (persistServer) await persistServer.stop();
      await stopChildProcess(targetProc);
      fs.rmSync(persistWsDir, { recursive: true, force: true });
      fs.rmSync(targetTmpDir, { recursive: true, force: true });
    }
  });
});
