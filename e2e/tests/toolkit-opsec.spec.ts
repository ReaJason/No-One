import { expect, test } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { prepareRealJavaGenDir } from './helpers/javagen';
import { startInProcessNodeTarget } from './helpers/nodeMiddleware';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import { openGenerator, selectWizardRuntime, switchEditSiteTab } from './helpers/siteWizard';

test.describe('OPSEC and Traffic Customizer E2E', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-toolkit-opsec-', { keepOpsecEnabled: true });
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('OPSEC alerts fire in SiteWorkspaceWindow on executed requests, skip 400 rejections, and sync across windows', async ({
    browser,
  }) => {
    const target = await startInProcessNodeTarget({ pathname: '/nnep' });
    const client = await createSessionClient(server.baseURL);

    const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
    const hubPage = await context.newPage();
    const sitePage = await context.newPage();
    const consoleErrors: string[] = [];
    hubPage.on('pageerror', (e) => consoleErrors.push(e.message));
    sitePage.on('pageerror', (e) => consoleErrors.push(e.message));

    try {
      await hubPage.goto(server.baseURL);
      await openGenerator(hubPage);
      await selectWizardRuntime(hubPage, 'nodejs');
      const previewPromise = hubPage.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await hubPage.getByTestId('builtin-generate-btn').click();
      const previewResp = await previewPromise;
      expect(previewResp.ok()).toBeTruthy();
      const scriptContent: string = (await previewResp.json()).script.content;
      target.setMiddlewareFromCode(scriptContent);

      await hubPage.getByTestId('generator-pair-site-btn').click();
      await hubPage.getByTestId('create-site-name').fill('OPSEC Node Target');
      await hubPage.getByTestId('create-site-endpoint').fill(target.url);
      await expect(hubPage.getByTestId('create-site-disable-opsec')).toHaveCount(0);
      await expect(hubPage.getByTestId('create-site-opsec-note')).toBeVisible({
        timeout: 15_000,
      });
      await expect(hubPage.getByTestId('create-site-open-opsec-settings-btn')).toBeVisible();
      const createPromise = hubPage.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await hubPage.getByTestId('create-site-submit').click();
      const createdSiteId: string = (await (await createPromise).json()).site.id;

      await sitePage.goto(`${server.baseURL}/sites/${createdSiteId}?tab=terminal`);
      await expect(sitePage.getByTestId('terminal-view')).toBeVisible({ timeout: 20_000 });
      await expect(sitePage.getByTestId('terminal-opsec-warning')).toBeVisible();

      // 400 pre-execution rejection must not emit X-NoOne-OPSEC or trigger opsec-no-opsec-alert
      const badHeader = await sitePage.evaluate(async (siteId) => {
        const token =
          document.querySelector('meta[name="noone-token"]')?.getAttribute('content') || '';
        const res = await fetch(`/api/sites/${encodeURIComponent(siteId)}/cmd/exec`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            ...(token ? { 'X-NoOne-Token': token } : {}),
          },
          body: '{',
        });
        return { status: res.status, opsec: res.headers.get('X-NoOne-OPSEC') };
      }, createdSiteId);
      expect(badHeader.status).toBe(400);
      expect(badHeader.opsec).toBeNull();
      await expect(sitePage.getByTestId('opsec-no-opsec-alert')).toHaveCount(0);

      const readOpsecEnabled = async () => {
        const res = await client.json<{ enabled: boolean }>('GET', '/api/opsec');
        return res.data.enabled;
      };

      // OPSEC intercepts the first command before it reaches the target.
      const cmdInput = sitePage.getByTestId('terminal-cmd-input');
      await cmdInput.fill('echo opsec_live_check');
      await sitePage.getByTestId('terminal-run-btn').click();
      const blocked = sitePage.getByTestId('terminal-opsec-blocked');
      await expect(blocked).toBeVisible({ timeout: 15_000 });
      await expect(blocked).toContainText('echo opsec_live_check');
      await expect(sitePage.getByTestId('terminal-entry')).toHaveCount(1);
      await expect(sitePage.getByTestId('opsec-no-opsec-alert')).toHaveCount(0);
      expect(await readOpsecEnabled()).toBe(true);

      // The warning's Disable OPSEC button turns the workspace setting off and reruns the command.
      const disableRespPromise = sitePage.waitForResponse(
        (r) => r.url().endsWith('/api/opsec') && r.request().method() === 'PUT'
      );
      await sitePage.getByTestId('terminal-opsec-blocked-disable-btn').click();
      expect((await disableRespPromise).ok()).toBeTruthy();
      await expect(blocked).toHaveCount(0);
      await expect(sitePage.getByTestId('terminal-opsec-warning')).toHaveCount(0);
      await expect(sitePage.getByTestId('terminal-entry')).toHaveCount(2, { timeout: 15_000 });
      await expect(sitePage.getByTestId('terminal-entry').nth(1)).toContainText('opsec_live_check');
      expect(await readOpsecEnabled()).toBe(false);

      // In-process runtime code (archive.pack) handles common operations without cmd.exec.
      const codeRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-code-op-'));
      fs.writeFileSync(path.join(codeRoot, 'sample.txt'), 'archive from target runtime code\n');
      const zipPath = path.join(codeRoot, 'sample.zip');
      const extractDir = path.join(codeRoot, 'extracted');
      await sitePage.getByTestId('terminal-code-ops-trigger').click();
      await sitePage.getByTestId('terminal-code-op-zip-compress').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toBeVisible();
      await sitePage.getByTestId('terminal-code-op-paths').fill(codeRoot);
      await sitePage.getByTestId('terminal-code-op-output').fill(zipPath);
      await sitePage.getByTestId('terminal-code-op-include-root').click();
      await sitePage.getByTestId('terminal-code-op-submit').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toHaveCount(0, {
        timeout: 15_000,
      });
      expect(fs.existsSync(zipPath)).toBe(true);
      expect(fs.readFileSync(zipPath).subarray(0, 2).toString()).toBe('PK');
      await expect(sitePage.getByTestId('terminal-entry').last()).toContainText('archive.pack');

      await sitePage.getByTestId('terminal-code-ops-trigger').click();
      await sitePage.getByTestId('terminal-code-op-zip-extract').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toBeVisible();
      await sitePage.getByTestId('terminal-code-op-archive').fill(zipPath);
      await sitePage.getByTestId('terminal-code-op-extract-output').fill(extractDir);
      await sitePage.getByTestId('terminal-code-op-submit').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toHaveCount(0, {
        timeout: 15_000,
      });
      expect(fs.readFileSync(path.join(extractDir, 'sample.txt'), 'utf8')).toContain(
        'archive from target runtime code'
      );

      // Custom shell path and command template persist as terminal preferences and reach cmd.exec.
      await sitePage.getByTestId('terminal-options-trigger').click();
      const shellPathInput = sitePage.getByTestId('terminal-shell-path-input');
      await expect(shellPathInput).toBeVisible();
      await shellPathInput.fill('/bin/bash');
      await shellPathInput.press('Enter');
      const commandTemplate =
        "printf 'NOONE_TEMPLATE_START\\n'; {{command}}; printf '\\nNOONE_TEMPLATE_END\\n'";
      const templateInput = sitePage.getByTestId('terminal-command-template-input');
      await templateInput.fill(commandTemplate);
      await templateInput.press('Tab');
      await sitePage.keyboard.press('Escape');
      await expect(templateInput).toHaveCount(0);
      await cmdInput.fill('echo shell=$0');
      await sitePage.getByTestId('terminal-run-btn').click();
      const lastEntry = sitePage.getByTestId('terminal-entry').last();
      await expect(lastEntry).toContainText('shell=/bin/bash', { timeout: 15_000 });
      await expect(lastEntry).toContainText('NOONE_TEMPLATE_START');
      await expect(lastEntry).toContainText('NOONE_TEMPLATE_END');
      await expect
        .poll(async () => {
          const res = await client.json<{
            preferences?: { terminal?: { shell_path?: string } };
          }>('GET', `/api/sites/${encodeURIComponent(createdSiteId)}/preferences`);
          return res.data.preferences?.terminal?.shell_path ?? '';
        })
        .toBe('/bin/bash');
      await expect
        .poll(async () => {
          const res = await client.json<{
            preferences?: { terminal?: { command_template?: string } };
          }>('GET', `/api/sites/${encodeURIComponent(createdSiteId)}/preferences`);
          return res.data.preferences?.terminal?.command_template ?? '';
        })
        .toBe(commandTemplate);

      // Re-enabling OPSEC in Settings syncs to the open SiteWorkspaceWindow via BroadcastChannel.
      await hubPage.goto(`${server.baseURL}/?tab=settings&settingsTab=opsec`);
      await expect(hubPage.getByTestId('settings-pane-opsec')).toBeVisible();
      await expect(hubPage.getByTestId('opsec-operation-net.procnet')).toBeVisible();
      await expect(hubPage.getByTestId('opsec-operation-transport.upgrade')).toBeVisible();
      const opsecDescriptions = await hubPage
        .locator('[data-testid^="opsec-operation-"] p')
        .allTextContents();
      expect(opsecDescriptions.length).toBeGreaterThanOrEqual(19);
      expect(opsecDescriptions.every((text) => text.trim().length > 0)).toBe(true);
      expect(new Set(opsecDescriptions).size).toBe(opsecDescriptions.length);
      await expect(
        hubPage.locator('[data-testid^="opsec-operation-"] [data-slot="badge"]')
      ).toHaveCount(0);
      await hubPage.getByTestId('opsec-mode-switch').click();
      await expect(sitePage.getByTestId('terminal-opsec-warning')).toBeVisible({
        timeout: 10_000,
      });

      // Non-command NO OPSEC operations stay warning-only: archive emits the compact top-center alert.
      const zipPath2 = path.join(codeRoot, 'sample-again.zip');
      await sitePage.getByTestId('terminal-code-ops-trigger').click();
      await sitePage.getByTestId('terminal-code-op-zip-compress').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toBeVisible();
      await sitePage.getByTestId('terminal-code-op-paths').fill(codeRoot);
      await sitePage.getByTestId('terminal-code-op-output').fill(zipPath2);
      await sitePage.getByTestId('terminal-code-op-include-root').click();
      await sitePage.getByTestId('terminal-code-op-submit').click();
      await expect(sitePage.getByTestId('terminal-code-op-modal')).toHaveCount(0, {
        timeout: 15_000,
      });
      const opsecAlert = sitePage.getByTestId('opsec-no-opsec-alert');
      await expect(opsecAlert).toBeVisible({ timeout: 15_000 });
      await expect(opsecAlert).toContainText(/file|文件/i);
      await expect.poll(async () => Math.round((await opsecAlert.boundingBox())?.y ?? 0)).toBe(60);
      const alertBox = await opsecAlert.boundingBox();
      const viewport = sitePage.viewportSize();
      expect(alertBox).not.toBeNull();
      expect(viewport).not.toBeNull();
      if (alertBox && viewport) {
        expect(alertBox.y).toBeGreaterThanOrEqual(54);
        expect(alertBox.y).toBeLessThanOrEqual(68);
        expect(alertBox.height).toBeLessThanOrEqual(46);
        expect(Math.abs(alertBox.x + alertBox.width / 2 - viewport.width / 2)).toBeLessThanOrEqual(
          24
        );
      }
      await sitePage.getByTestId('opsec-alert-dismiss').click();
      await expect(opsecAlert).toHaveCount(0);

      // The persistent banner button also disables OPSEC and syncs back to Settings.
      await sitePage.getByTestId('terminal-opsec-disable-btn').click();
      await expect(sitePage.getByTestId('terminal-opsec-warning')).toHaveCount(0, {
        timeout: 10_000,
      });
      expect(await readOpsecEnabled()).toBe(false);
      await expect(hubPage.getByTestId('opsec-mode-switch')).toHaveAttribute(
        'aria-checked',
        'false'
      );

      // Audit log records settings.opsec.update
      await hubPage.getByTestId('nav-local').click();
      await expect(hubPage.getByTestId('activity-table')).toContainText('settings.opsec.update');

      expect(consoleErrors).toEqual([]);
    } finally {
      await context.close();
      await target.stop();
    }
  });

  test('CreateSiteModal shows OPSEC status note with Settings -> OPSEC link without mutating global OPSEC', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    await page.goto(server.baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    expect((await previewPromise).ok()).toBeTruthy();
    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('OPSEC note site');
    await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/nnep');
    await expect(page.getByTestId('create-site-disable-opsec')).toHaveCount(0);
    await expect(page.getByTestId('create-site-opsec-note')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('create-site-open-opsec-settings-btn').click();
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
    await expect(page.getByTestId('settings-view')).toBeVisible();
    const client = await createSessionClient(server.baseURL);
    const opsecStatus = await client.json<{ enabled: boolean }>('GET', '/api/opsec');
    expect(opsecStatus.data.enabled).toBe(true);
    expect(consoleErrors).toEqual([]);
  });

  test('TrafficCustomizerPanel supports body, query, and header carriers with random padding toggle', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));

    await page.goto(server.baseURL);
    await page.getByTestId('nav-traffic-profiles').click();
    await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

    await page.getByTestId('tp-library-new-btn').click();
    await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
    await page.getByTestId('tp-library-dialog-name').fill('Three Carrier Profile');
    await page.getByTestId('tp-library-dialog-submit').click();
    await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

    await expect(page.getByTestId('tp-customizer')).toBeVisible();
    await page.getByTestId('tp-custom-req-query').click();
    await page.getByTestId('tp-custom-req-field').fill('qdata');

    await page.getByTestId('tp-custom-req-header').click();
    const headerEncodings = await page
      .getByTestId('tp-custom-req-encoding')
      .locator('option')
      .allTextContents();
    expect(headerEncodings.join(' ')).not.toMatch(/\bRaw\b|原始/);

    await page.getByTestId('tp-custom-req-body').click();
    const bodyEncodings = await page
      .getByTestId('tp-custom-req-encoding')
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(bodyEncodings).toContain('raw');

    await page.getByTestId('tp-custom-random-toggle').click();
    await expect(page.getByTestId('tp-custom-random-name')).toBeVisible();
    await page.getByTestId('tp-custom-random-toggle').click();
    await expect(page.getByTestId('tp-custom-random-name')).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  });
});

test.describe('Suo5 & File-to-Memory JavaGen E2E', () => {
  test('GeneratorView exposes Suo5 and File-to-Memory history while CreateSiteModal hides Suo5', async ({
    page,
  }) => {
    const javagen = prepareRealJavaGenDir('noone-e2e-javagen-toolkit-');
    test.skip(!javagen, 'javagen-cli/build/javagen-dist not built');

    const javagenServer = await startHeadlessServer('noone-e2e-suo5-', {
      keepOpsecEnabled: true,
      env: {
        NOONE_JAVAGEN_DIR: javagen!.dir,
        MYGO_DEV: undefined,
        MYGO_DEV_URL: undefined,
        MYGO_ENV: undefined,
      },
    });

    try {
      await page.goto(javagenServer.baseURL);

      // GeneratorView DOES expose Suo5 selector and File-to-Memory appends history
      await openGenerator(page);
      await selectWizardRuntime(page, 'java');
      const jspPreviewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const jspScript: string = (await (await jspPreviewPromise).json()).script.content;

      await page.getByTestId('javagen-mode-advanced').click();
      await expect(page.getByTestId('javagen-shell-tool')).toBeVisible({ timeout: 15_000 });
      await expect(
        page.getByTestId('create-site-script-panel').getByTestId('generator-pair-site-btn')
      ).toBeVisible();
      const rightHeaderBeforeSuo5 = await page.getByTestId('generator-right-header').boundingBox();
      const profileCardBeforeSuo5 = await page.getByTestId('generator-profile-card').boundingBox();
      const shellToolBeforeSuo5 = await page.getByTestId('javagen-shell-tool').boundingBox();
      await page.getByTestId('javagen-shell-tool-suo5').click();
      await expect(page.getByTestId('javagen-suo5-gate-section')).toBeVisible();
      await expect(page.getByTestId('javagen-suo5-gate-toggle')).toHaveAttribute(
        'aria-expanded',
        'false'
      );
      await expect(page.getByTestId('javagen-suo5-gate-fields')).toHaveCount(0);
      await expect(page.getByTestId('generator-profile-suo5-bypass')).toBeVisible();
      const profileCardDuringSuo5 = await page
        .getByTestId('generator-profile-suo5-bypass')
        .boundingBox();
      const shellToolDuringSuo5 = await page.getByTestId('javagen-shell-tool').boundingBox();
      expect(
        profileCardBeforeSuo5 && profileCardDuringSuo5 && shellToolBeforeSuo5 && shellToolDuringSuo5
      ).toBeTruthy();
      expect(
        Math.abs(profileCardDuringSuo5!.height - profileCardBeforeSuo5!.height)
      ).toBeLessThanOrEqual(1);
      expect(Math.abs(shellToolDuringSuo5!.y - shellToolBeforeSuo5!.y)).toBeLessThanOrEqual(1);
      await page.getByTestId('javagen-suo5-gate-toggle').click();
      await expect(page.getByTestId('javagen-suo5-gate-fields')).toBeVisible();
      await expect(page.getByTestId('generator-profile-select')).toHaveCount(0);
      await expect(page.getByTestId('generator-pair-site-btn')).toHaveCount(0);
      await expect(page.getByTestId('generator-pair-site-action')).toHaveCount(0);
      await expect(page.getByTestId('generator-suo5-external-badge')).toBeVisible();
      const rightHeaderDuringSuo5 = await page.getByTestId('generator-right-header').boundingBox();
      expect(rightHeaderBeforeSuo5 && rightHeaderDuringSuo5).toBeTruthy();
      expect(Math.abs(rightHeaderDuringSuo5!.y - rightHeaderBeforeSuo5!.y)).toBeLessThanOrEqual(1);
      expect(
        Math.abs(rightHeaderDuringSuo5!.height - rightHeaderBeforeSuo5!.height)
      ).toBeLessThanOrEqual(2);

      // File-to-memory conversion while Suo5 is selected switches back to NoOne and restores Pair Target URL
      await page.getByTestId('generator-file-to-memory-btn').click();
      await expect(page.getByTestId('fs-file-to-memory-dialog')).toBeVisible();
      await page.getByTestId('file-to-memory-source').fill(jspScript);
      await expect(page.getByTestId('file-to-memory-identity')).toBeVisible();
      const historyPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/generator/history') && r.request().method() === 'POST'
      );
      await page.getByTestId('file-to-memory-submit').click();
      const historyResp = await historyPromise;
      expect(historyResp.ok()).toBeTruthy();
      await expect(page.getByTestId('fs-file-to-memory-dialog')).toBeHidden({ timeout: 20_000 });
      await expect(page.getByTestId('generator-history-toggle-btn')).toContainText('2');
      await expect(page.getByTestId('javagen-shell-tool-noone')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await expect(page.getByTestId('generator-pair-site-btn')).toBeVisible();

      // Suo5 generation hides Pair Target URL, omits NNEP contract hash, and marks Suo5 in history
      await page.getByTestId('javagen-shell-tool-suo5').click();
      await expect(page.getByTestId('javagen-suo5-gate-section')).toBeVisible();
      await expect(page.getByTestId('javagen-suo5-gate-toggle')).toHaveAttribute(
        'aria-expanded',
        'false'
      );
      await expect(page.getByTestId('generator-pair-site-btn')).toHaveCount(0);
      const suo5PreviewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      const suo5HistoryPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/generator/history') && r.request().method() === 'POST'
      );
      await page.getByTestId('javagen-generate-btn').click();
      const suo5PreviewResp = await suo5PreviewPromise;
      expect(suo5PreviewResp.ok()).toBeTruthy();
      const suo5HistoryResp = await suo5HistoryPromise;
      expect(suo5HistoryResp.ok()).toBeTruthy();
      await expect(page.getByTestId('generator-history-toggle-btn')).toContainText('3');
      await expect(page.getByTestId('generator-pair-site-btn')).toHaveCount(0);
      await expect(page.getByTestId('script-suo5-badge')).toBeVisible();
      await expect(page.getByTestId('script-contract-hash')).toHaveCount(0);
      await page.getByTestId('generator-history-toggle-btn').click();
      await expect(page.getByTestId('generator-history-panel')).toBeVisible();
      const firstHistoryItem = page.locator('[data-testid^="generator-history-item-"]').first();
      const firstHistoryTestId = await firstHistoryItem.getAttribute('data-testid');
      expect(firstHistoryTestId).toBeTruthy();
      const firstHistoryId = firstHistoryTestId!.replace('generator-history-item-', '');
      await expect(page.getByTestId(`generator-history-suo5-${firstHistoryId}`)).toBeVisible();
      await expect(page.getByTestId(`generator-history-pair-${firstHistoryId}`)).toHaveCount(0);
      await expect(page.getByTestId(`generator-history-delete-${firstHistoryId}`)).toBeVisible();
      await expect(page.locator('[data-testid^="generator-history-pair-"]').first()).toBeVisible();
      await page.getByTestId('generator-history-close-btn').click();
      await page.getByTestId('javagen-shell-tool-noone').click();
      await expect(page.getByTestId('generator-pair-site-btn')).toBeVisible();

      // EditSiteModal (via ScriptPreviewPanel) must NOT expose Suo5 selector
      await page.getByTestId('generator-pair-site-btn').click();
      await page.getByTestId('create-site-name').fill('Java NoSuo5 Site');
      await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/noone.jsp');
      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const javaSiteId: string = (await (await createPromise).json()).site.id;

      await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
      await page.getByTestId('nav-home').click();
      await page.getByTestId(`site-actions-menu-${javaSiteId}`).click();
      await page.getByTestId(`edit-site-${javaSiteId}`).click();
      await expect(page.getByTestId('edit-site-modal')).toBeVisible();
      await switchEditSiteTab(page, 'script');
      await page.getByTestId('javagen-mode-advanced').click();
      await expect(page.getByTestId('javagen-advanced-form')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('javagen-shell-tool')).toHaveCount(0);
    } finally {
      await javagenServer.stop();
      javagen!.cleanup();
    }
  });
});
