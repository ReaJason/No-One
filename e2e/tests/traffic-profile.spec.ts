import { expect, test } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { installClipboardSpy, readCopiedText } from './helpers/clipboard';
import { startSpawnedNodeTarget, type SpawnedNodeTarget } from './helpers/nodeMiddleware';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  getSelectOptionValues,
  openGenerator,
  selectWizardRuntime,
  switchEditSiteTab,
} from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let connectorTarget: SpawnedNodeTarget | null = null;
let tmpDownloadDir = '';

async function readMcpToolsCount(page: import('@playwright/test').Page): Promise<number> {
  const text = (await page.getByTestId('mcp-tools-count').textContent()) ?? '';
  const match = text.match(/\d+/);
  expect(match, `expected numeric MCP tool count in ${JSON.stringify(text)}`).not.toBeNull();
  return Number.parseInt(match![0], 10);
}

function createDeferred(): { promise: Promise<void>; resolve: () => void } {
  let resolve!: () => void;
  const promise = new Promise<void>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-tp-');
  tmpDownloadDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-conn-'));
});

test.afterAll(async () => {
  await connectorTarget?.stop();
  connectorTarget = null;
  await server?.stop();
  server = null;
  if (tmpDownloadDir && fs.existsSync(tmpDownloadDir)) {
    fs.rmSync(tmpDownloadDir, { recursive: true, force: true });
  }
});

test('Traffic Profile full workflow: library CRUD, live Node.js connector handshake, drift two-step flow, MCP metadata & audit logs', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);
  const client = await createSessionClient(server!.baseURL);

  await installClipboardSpy(page.context());
  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-traffic-profiles')).toBeVisible();

  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  await page.getByTestId('tp-library-search-input').fill('soap');
  await expect(page.locator('[data-testid^="traffic-profile-card-"]')).toHaveCount(1);
  await expect(page.getByTestId('traffic-profile-card-nnep-soap-v1')).toBeVisible();
  await page.getByTestId('tp-library-search-clear').click();
  await expect(page.getByTestId('traffic-profile-card-nnep-json-api-v1')).toBeVisible();

  const scrollIsolation = await page.evaluate(async () => {
    const docEl = document.scrollingElement || document.documentElement;
    const listEl = document.querySelector<HTMLElement>('[data-testid="tp-library-scroll"]')!;
    const detailEl = document.querySelector<HTMLElement>('[data-testid="tp-detail-scroll"]')!;
    const detailHeader = document.querySelector<HTMLElement>('[data-testid="tp-detail-header"]')!;
    const headerTopBefore = detailHeader.getBoundingClientRect().top;

    detailEl.scrollTop = 320;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const afterDetailScroll = {
      docScrollTop: docEl.scrollTop,
      listScrollTop: listEl.scrollTop,
      detailScrollTop: detailEl.scrollTop,
      headerTopAfter: detailHeader.getBoundingClientRect().top,
    };
    detailEl.scrollTop = 0;
    return { headerTopBefore, ...afterDetailScroll };
  });
  expect(scrollIsolation.docScrollTop).toBe(0);
  expect(scrollIsolation.listScrollTop).toBe(0);
  expect(scrollIsolation.detailScrollTop).toBeGreaterThan(0);
  expect(Math.abs(scrollIsolation.headerTopAfter - scrollIsolation.headerTopBefore)).toBeLessThan(
    1
  );

  const originalViewport = page.viewportSize();
  await page.setViewportSize({ width: 1600, height: 900 });
  const jsonBuiltinCard = page.getByTestId('traffic-profile-card-nnep-json-api-v1');
  await expect(jsonBuiltinCard).toBeVisible();
  await jsonBuiltinCard.click();

  const headerLayout = await page.evaluate(() => {
    const libHeader = document.querySelector<HTMLElement>('[data-testid="tp-library-header"]')!;
    const detailHeader = document.querySelector<HTMLElement>('[data-testid="tp-detail-header"]')!;
    const newBtn = document.querySelector<HTMLElement>('[data-testid="tp-library-new-btn"]')!;
    const importBtn = document.querySelector<HTMLElement>('[data-testid="tp-library-import-btn"]')!;
    const refreshBtn = document.querySelector<HTMLElement>(
      '[data-testid="tp-library-refresh-btn"]'
    )!;
    const titleEl = detailHeader.querySelector<HTMLElement>('h3')!;
    const previewBtn = document.querySelector<HTMLElement>(
      '[data-testid="tp-library-preview-btn"]'
    )!;
    const exportBtn = document.querySelector<HTMLElement>('[data-testid="tp-library-export-btn"]')!;
    const libRect = libHeader.getBoundingClientRect();
    const detailRect = detailHeader.getBoundingClientRect();
    const newRect = newBtn.getBoundingClientRect();
    const importRect = importBtn.getBoundingClientRect();
    const refreshRect = refreshBtn.getBoundingClientRect();
    const titleRect = titleEl.getBoundingClientRect();
    const previewRect = previewBtn.getBoundingClientRect();
    const exportRect = exportBtn.getBoundingClientRect();
    return {
      libTop: libRect.top,
      detailTop: detailRect.top,
      detailLeft: detailRect.left,
      detailRight: detailRect.right,
      newRight: newRect.right,
      importRight: importRect.right,
      refreshRight: refreshRect.right,
      titleTop: titleRect.top,
      previewTop: previewRect.top,
      exportTop: exportRect.top,
      exportRight: exportRect.right,
    };
  });
  expect(Math.abs(headerLayout.libTop - headerLayout.detailTop)).toBeLessThanOrEqual(2);
  expect(headerLayout.newRight).toBeLessThanOrEqual(headerLayout.detailLeft);
  expect(headerLayout.importRight).toBeLessThanOrEqual(headerLayout.detailLeft);
  expect(headerLayout.refreshRight).toBeLessThanOrEqual(headerLayout.detailLeft);
  expect(Math.abs(headerLayout.titleTop - headerLayout.previewTop)).toBeLessThanOrEqual(4);
  expect(Math.abs(headerLayout.titleTop - headerLayout.exportTop)).toBeLessThanOrEqual(4);
  expect(headerLayout.exportRight).toBeLessThanOrEqual(headerLayout.detailRight + 1);

  await page.getByTestId('traffic-profile-card-nnep-soap-v1').click();
  await expect(page.getByTestId('tp-detail-header')).toContainText('SOAP 1.1 XML envelope');

  if (originalViewport) {
    await page.setViewportSize(originalViewport);
  }
  await jsonBuiltinCard.click();
  await expect(page.getByTestId('tp-library-save-btn')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-delete-btn')).toHaveCount(0);
  await expect(page.getByTestId('tp-password-card')).toBeVisible();
  const initialProfilePw = await page.getByTestId('tp-password-input').inputValue();
  expect(initialProfilePw.length).toBeGreaterThanOrEqual(8);
  await page.getByTestId('tp-password-input').fill('e2e-json-profile-pass');
  const pwUpdateResp = page.waitForResponse(
    (r) =>
      r.url().endsWith('/api/traffic-profiles/nnep-json-api-v1/password') &&
      r.request().method() === 'PATCH'
  );
  await page.getByTestId('tp-save-password-btn').click();
  expect((await pwUpdateResp).ok()).toBeTruthy();
  await expect(page.getByTestId('tp-password-input')).toHaveValue('e2e-json-profile-pass');

  await expect(page.getByTestId('tp-burp-workbench')).toBeVisible();
  await expect(page.getByTestId('tp-http-request-pane')).toBeVisible();
  await expect(page.getByTestId('tp-http-response-pane')).toBeVisible();

  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-request')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-response')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-json-badge')).toBeVisible();

  await page.getByTestId('traffic-profile-card-nnep-get-header-v1').click();
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText('4 KiB');
  await expect(page.getByTestId('traffic-preview-json-badge')).toHaveCount(0);

  await page.getByTestId('traffic-profile-card-nnep-json-stealth-v1').click();
  await expect(page.getByTestId('tp-custom-chunk-delay-toggle')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('tp-custom-chunk-delay-min')).toHaveValue('10');
  await expect(page.getByTestId('tp-custom-chunk-delay-max')).toHaveValue('60');
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-preview-json-badge')).toBeVisible();
  const stealthPreviewText =
    (await page.getByTestId('traffic-preview-request').textContent()) ?? '';
  expect(stealthPreviewText).toContain('"pad"');
  expect(stealthPreviewText).toContain('"nonce"');
  expect(stealthPreviewText).not.toContain('{{');

  await jsonBuiltinCard.click();
  await page.getByTestId('tp-burp-clone-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Blue Team Custom JSON');
  await page.getByTestId('tp-library-dialog-desc').fill('Custom profile created in E2E');
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

  await expect(page.getByTestId('tp-http-request-editor')).toBeVisible();
  await page
    .getByTestId('tp-http-request-editor')
    .fill(
      [
        'POST /api/v2/sync HTTP/1.1',
        'Host: target.example',
        'Content-Type: application/json',
        'X-Api-Channel: burp-custom-v1',
        '',
        '{"burp_req":"{{payload}}"}',
      ].join('\n')
    );
  await page
    .getByTestId('tp-http-response-editor')
    .fill(
      [
        'HTTP/1.1 201 Created',
        'Content-Type: application/json',
        '',
        '{"burp_resp":"{{payload}}"}',
      ].join('\n')
    );
  await expect(page.getByTestId('tp-http-request-error')).toHaveCount(0);
  await expect(page.getByTestId('tp-http-response-error')).toHaveCount(0);
  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-preview-request')).toContainText('burp-custom-v1');
  await expect(page.getByTestId('traffic-preview-request')).toContainText('burp_req');
  await expect(page.getByTestId('traffic-preview-response')).toContainText('201');
  await expect(page.getByTestId('traffic-preview-response')).toContainText('burp_resp');
  await page.getByTestId('tp-http-tab-edit').click();

  await page.getByTestId('tp-tls-fingerprint').selectOption('custom');
  await expect(page.getByTestId('tp-tls-ja3')).toBeVisible();
  await expect(page.getByTestId('tp-tls-ja3-error')).toBeVisible();
  await expect(page.getByTestId('tp-library-save-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-library-preview-btn')).toBeDisabled();
  await page.getByTestId('tp-tls-ja3-tpl-chrome_133').click();
  await expect(page.getByTestId('tp-tls-ja3-error')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-save-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-library-preview-btn')).toBeEnabled();

  await expect(page.getByTestId('tp-library-edit-name')).toHaveValue('Blue Team Custom JSON');
  await page.getByTestId('tp-library-edit-name').fill('Blue Team JSON v2');
  await page.getByTestId('tp-custom-chunk-delay-toggle').click();
  await page.getByTestId('tp-custom-chunk-delay-min').fill('25');
  await page.getByTestId('tp-custom-chunk-delay-max').fill('90');
  await page.getByTestId('tp-custom-chunk-delay-max').blur();
  await page.getByTestId('tp-library-save-btn').click();
  await expect(page.getByTestId('traffic-profiles-view')).toContainText('Blue Team JSON v2');
  const savedProfiles = await client.json<{
    traffic_profiles: Array<{
      name: string;
      request: { chunk_delay_min_ms?: number; chunk_delay_max_ms?: number };
    }>;
  }>('GET', '/api/traffic-profiles');
  const savedCustom = savedProfiles.data.traffic_profiles.find(
    (item) => item.name === 'Blue Team JSON v2'
  );
  expect(savedCustom?.request.chunk_delay_min_ms).toBe(25);
  expect(savedCustom?.request.chunk_delay_max_ms).toBe(90);

  await page.getByTestId('tp-req-carrier').selectOption('form_field');
  await expect(page.getByTestId('tp-req-encoding-base64')).toBeDisabled();
  await page.getByTestId('tp-resp-carrier-header').click();
  await expect(page.getByTestId('tp-resp-encoding-raw')).toBeDisabled();
  await expect(page.getByTestId('tp-resp-encoding-base64')).toBeDisabled();

  await page.getByTestId('traffic-profile-mode-json').click();
  await page.getByTestId('traffic-profile-editor').fill('{ broken json');
  await expect(page.getByTestId('traffic-profile-mode-structured')).toBeDisabled();
  await expect(page.getByTestId('traffic-profile-json-error')).toBeVisible();
  await page.getByTestId('traffic-profile-json-reset-btn').click();
  await expect(page.getByTestId('traffic-profile-json-error')).toHaveCount(0);
  await expect(page.getByTestId('traffic-profile-mode-structured')).toBeEnabled();

  await page.getByTestId('tp-library-delete-btn').click();
  await expect(page.getByTestId('tp-library-delete-dialog')).toBeVisible();
  await page.getByTestId('tp-library-delete-confirm').click();
  await expect(page.getByTestId('traffic-profiles-view')).not.toContainText('Blue Team JSON v2');

  await jsonBuiltinCard.click();
  await page.getByTestId('tp-library-export-btn').click();
  const copiedProfileRaw = await readCopiedText(page);
  const copiedProfileObj = JSON.parse(copiedProfileRaw) as {
    name: string;
    password?: string;
    request: { method: string };
  };
  expect(copiedProfileObj.name).toBe('JSON REST API Envelope');
  expect(copiedProfileObj.password).toBe('e2e-json-profile-pass');

  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-paste-btn').click();
  await expect(page.getByTestId('tp-import-preview-section')).toBeVisible();
  await expect(page.getByTestId('tp-import-conflict-badge-0')).toBeVisible();
  await expect(page.getByTestId('tp-import-password-mode')).toHaveValue('keep');
  await expect(page.getByTestId('tp-import-submit-btn')).toBeEnabled();
  await page.getByTestId('tp-import-submit-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);

  const importedCustomName = await page.getByTestId('tp-library-edit-name').inputValue();
  expect(importedCustomName).toContain('JSON REST API Envelope');
  await expect(page.getByTestId('tp-password-input')).toHaveValue('e2e-json-profile-pass');

  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-textarea').fill(
    JSON.stringify({
      ...JSON.parse(copiedProfileRaw),
      name: importedCustomName,
      description: 'Updated via clipboard JSON import',
    })
  );
  await expect(page.getByTestId('tp-import-conflict-policy')).toHaveValue('update_existing');
  await expect(page.getByTestId('tp-import-submit-btn')).toBeEnabled();
  await page.getByTestId('tp-import-submit-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-edit-desc')).toHaveValue(
    'Updated via clipboard JSON import'
  );

  await page.getByTestId('tp-library-delete-btn').click();
  await expect(page.getByTestId('tp-library-delete-dialog')).toBeVisible();
  await page.getByTestId('tp-library-delete-confirm').click();
  await expect(page.getByTestId('traffic-profiles-view')).not.toContainText(importedCustomName);

  await jsonBuiltinCard.click();
  await page.getByTestId('tp-open-generator-btn').click();
  await expect(page.getByTestId('generator-view')).toBeVisible();
  await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-json-api-v1');
  await expect(page.getByTestId('generator-profile-password')).toHaveText('e2e-json-profile-pass');
  await selectWizardRuntime(page, 'nodejs');

  const jsonPreviewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const jsonPreviewResp = await jsonPreviewPromise;
  expect(jsonPreviewResp.ok()).toBeTruthy();
  const jsonPreviewBody = (await jsonPreviewResp.json()) as { script: { content: string } };
  expect(jsonPreviewBody.script.content).toContain('X-Api-Channel');
  await expect(page.getByTestId('script-contract-hash')).toBeVisible();

  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByTestId('create-site-download-script').click(),
  ]);
  const downloadedScriptPath = path.join(tmpDownloadDir, 'noone-connector.cjs');
  await download.saveAs(downloadedScriptPath);
  const downloadedScriptContent = fs.readFileSync(downloadedScriptPath, 'utf8');

  connectorTarget = await startSpawnedNodeTarget(downloadedScriptContent, {
    tmpDir: tmpDownloadDir,
    middlewareFilename: 'noone-connector-run.cjs',
  });
  const telemetryEndpoint = `http://127.0.0.1:${connectorTarget.port}/api/v1/telemetry`;

  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(page.getByTestId('create-site-profile-select')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-summary')).toHaveCount(0);
  await expect(page.getByTestId('create-site-modal')).toContainText('JSON REST API Envelope');
  await page.getByTestId('create-site-name').fill('Node JSON Traffic Site');
  await page.getByTestId('create-site-endpoint').fill(telemetryEndpoint);
  await expect(page.getByTestId('advanced-options-content')).toBeVisible();
  await ensureAdvancedOptionsExpanded(page);
  await page.getByTestId('toggle-tls-options-btn').click();
  await page.getByTestId('create-site-tls-fingerprint').selectOption('custom');
  await expect(page.getByTestId('create-site-tls-ja3-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();
  await expect(page.getByTestId('create-site-test-btn')).toBeDisabled();
  await page.getByTestId('create-site-tls-fingerprint').selectOption('chrome');
  await expect(page.getByTestId('create-site-tls-ja3-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();
  await expect(page.getByTestId('create-site-test-btn')).toBeEnabled();
  await page.getByTestId('create-site-test-btn').click();
  await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('create-site-submit').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  await page.getByTestId('nav-home').click();
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await selectWizardRuntime(page, 'nodejs');
  await page.getByTestId('create-site-profile-select').selectOption('nnep-json-api-v1');
  await page.getByTestId('create-site-name').fill('Node JSON Traffic Site 2');
  await page.getByTestId('create-site-endpoint').fill(telemetryEndpoint);
  await page.getByTestId('create-site-test-btn').click();
  await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('create-site-submit').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  await expect(page.getByTestId('sites-table')).toContainText('Node JSON Traffic Site');
  await expect(page.getByTestId('sites-table')).toContainText('Node JSON Traffic Site 2');
  await expect(page.getByTestId('sites-table')).toContainText('JSON REST API Envelope');

  const sitesRes = await client.json<{
    sites: Array<{ id: string; name: string; traffic_profile?: { id?: string } }>;
  }>('GET', '/api/sites');
  expect(sitesRes.ok).toBeTruthy();
  const primarySite = sitesRes.data.sites.find((s) => s.name === 'Node JSON Traffic Site');
  expect(primarySite?.traffic_profile?.id).toBe('nnep-json-api-v1');
  expect(sitesRes.data.sites.length).toBe(2);

  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await jsonBuiltinCard.click();
  await expect(page.getByTestId('tp-in-use-badge')).toBeVisible();
  await expect(page.getByTestId('tp-in-use-alert')).toBeVisible();
  await expect(page.getByTestId('tp-password-input')).toBeDisabled();
  await expect(page.getByTestId('tp-save-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-rotate-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-copy-password-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-copy-psk-btn')).toBeEnabled();

  await page.getByTestId('tp-in-use-clone-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Locked Custom Profile E2E');
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);
  await expect(page.getByTestId('tp-library-save-btn')).toBeEnabled();
  await expect(page.getByTestId('tp-library-delete-btn')).toBeEnabled();
  await page.getByTestId('tp-library-export-btn').click();
  const lockedCustomExportedJSON = await readCopiedText(page);
  const createdProfilesRes = await client.json<{
    traffic_profiles: Array<{ id: string; name: string }>;
  }>('GET', '/api/traffic-profiles');
  const lockedCustomProfileId = createdProfilesRes.data.traffic_profiles.find(
    (p) => p.name === 'Locked Custom Profile E2E'
  )!.id;

  await page.getByTestId('nav-home').click();
  const siteId = primarySite!.id;
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`edit-site-${siteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  if (!(await page.getByTestId('traffic-profile-select').isVisible())) {
    await page.getByTestId('toggle-traffic-profile-btn').click();
  }
  await page.getByTestId('traffic-profile-select').selectOption(lockedCustomProfileId);
  const bindCustomResp = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('tp-apply-to-site-btn').click();
  expect((await bindCustomResp).ok()).toBeTruthy();
  await expect(page.getByTestId('tp-save-custom-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-delete-custom-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-save-copy-btn')).toBeEnabled();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await page.getByTestId(`traffic-profile-card-${lockedCustomProfileId}`).click();
  await expect(page.getByTestId('tp-in-use-badge')).toBeVisible();
  await expect(page.getByTestId('tp-library-edit-name')).toBeDisabled();
  await expect(page.getByTestId('tp-library-edit-desc')).toBeDisabled();
  await expect(page.getByTestId('tp-library-save-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-library-delete-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-password-input')).toBeDisabled();
  await expect(page.getByTestId('tp-rotate-password-btn')).toBeDisabled();
  await expect(page.getByTestId('tp-burp-clone-btn')).toBeVisible();

  await page.getByTestId('tp-library-import-btn').click();
  await expect(page.getByTestId('tp-import-modal')).toBeVisible();
  await page.getByTestId('tp-import-textarea').fill(lockedCustomExportedJSON);
  await expect(page.getByTestId('tp-import-conflict-badge-0')).toBeVisible();
  await expect(page.getByTestId('tp-import-conflict-policy')).toHaveValue('rename_copy');
  await expect(
    page.getByTestId('tp-import-conflict-policy').locator('option[value="update_existing"]')
  ).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('tp-import-unsaved-modal')).toBeVisible();
  await page.getByTestId('tp-import-unsaved-discard-btn').click();
  await expect(page.getByTestId('tp-import-unsaved-modal')).toHaveCount(0);
  await expect(page.getByTestId('tp-import-modal')).toHaveCount(0);

  await page.getByTestId('nav-home').click();
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`edit-site-${siteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  if (!(await page.getByTestId('traffic-profile-select').isVisible())) {
    await page.getByTestId('toggle-traffic-profile-btn').click();
  }
  await expect(page.getByTestId('traffic-profile-select')).toBeVisible();
  await page.getByTestId('traffic-profile-select').selectOption('nnep-form-submit-v1');

  await switchEditSiteTab(page, 'script');
  await page.getByTestId('regen-script-for-profile-btn').click();
  await expect(page.getByTestId('edit-script-two-step-guide')).toBeVisible();

  await page.getByTestId('two-step-apply-profile-btn').click();
  await expect(page.getByTestId('edit-script-two-step-guide')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('mcp-listen-addr')).toHaveValue(server!.mcpAddr);
  await expect(page.getByTestId('footer-mcp-status')).toHaveCount(0);
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-host', server!.mcpAddr);
  const initialToolsCount = await readMcpToolsCount(page);
  expect(initialToolsCount).toBeGreaterThanOrEqual(100);
  await page.getByTestId('mcp-tools-catalog-toggle').click();
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('list_traffic_profiles');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('preview_traffic_profile');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('send_http_request');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('exec_command');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('get_site_privilege_status');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('elevate_site');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('unelevate_site');
  await expect(page.getByTestId('mcp-tools-catalog')).toContainText('list_plugins');
  await expect(page.getByTestId('mcp-tools-group-cmd:exec')).toContainText('exec_command');
  await expect(page.getByTestId('mcp-tools-group-priv:read')).toContainText(
    'get_site_privilege_status'
  );
  await expect(page.getByTestId('mcp-tools-group-priv:manage')).toContainText('elevate_site');
  await expect(page.getByTestId('mcp-tools-group-plugin:manage')).toContainText('exec_plugin');
  await expect(page.getByTestId('mcp-tools-group-db:read')).toContainText('db_query');
  await expect(page.getByTestId('mcp-tools-group-db:write')).toContainText('db_execute');

  const mcpToggleBtn = page.getByTestId('mcp-toggle-btn');
  const mcpToggleSpinner = mcpToggleBtn.locator('[data-slot="spinner"]');
  const stopGate = createDeferred();
  const startGate = createDeferred();
  await page.route('**/api/mcp/stop', async (route) => {
    await stopGate.promise;
    await route.continue();
  });
  await page.route('**/api/mcp/start', async (route) => {
    await startGate.promise;
    await route.continue();
  });

  try {
    await mcpToggleBtn.click();
    await expect(mcpToggleSpinner).toBeVisible();
    stopGate.resolve();
    await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'stopped');
    await expect(mcpToggleSpinner).toHaveCount(0);
    expect(await readMcpToolsCount(page)).toBe(initialToolsCount);

    await mcpToggleBtn.click();
    await expect(mcpToggleSpinner).toBeVisible();
    startGate.resolve();
    await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-status', 'running');
    await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-mcp-host', server!.mcpAddr);
    await expect(mcpToggleSpinner).toHaveCount(0);
    expect(await readMcpToolsCount(page)).toBe(initialToolsCount);
  } finally {
    stopGate.resolve();
    startGate.resolve();
    await page.unroute('**/api/mcp/stop');
    await page.unroute('**/api/mcp/start');
  }

  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.create');
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.update');
  await expect(page.getByTestId('activity-table')).toContainText('traffic_profile.delete');
  await expect(page.getByTestId('activity-table')).toContainText('mcp.start');
  await expect(page.getByTestId('activity-table')).toContainText('mcp.stop');

  expect(consoleErrors).toEqual([]);
});

test('WebSocket Traffic Profile preset, protocol-aware editor options, and RawWebSocket wizard linkage', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);

  await installClipboardSpy(page.context());
  await page.goto(server!.baseURL);
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  const wsBuiltinCard = page.getByTestId('traffic-profile-card-nnep-ws-channel-v1');
  await expect(wsBuiltinCard).toBeVisible();
  await wsBuiltinCard.click();
  await expect(page.getByTestId('tp-ws-mode-notice')).toBeVisible();
  await expect(page.getByTestId('tp-req-method')).toHaveCount(0);

  await page.getByTestId('tp-library-preview-btn').click();
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText('Upgrade: websocket');
  await expect(page.getByTestId('traffic-profile-preview-box')).toContainText(
    '101 Switching Protocols'
  );

  await page.getByTestId('tp-library-new-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Custom WS Channel');
  await page.getByTestId('tp-library-dialog-protocol-ws').click();
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

  await expect(page.getByTestId('tp-ws-mode-notice')).toBeVisible();
  await expect(page.getByTestId('tp-req-method')).toHaveCount(0);
  expect(await getSelectOptionValues(page, 'tp-req-carrier')).toEqual(['raw_body', 'template']);
  await expect(page.getByTestId('tp-resp-carrier-header')).toHaveCount(0);
  await expect(page.getByTestId('tp-resp-carrier-cookie')).toHaveCount(0);
  const wsMatchLocations = await page
    .getByTestId('tp-match-rules-list')
    .locator('select')
    .first()
    .locator('option')
    .evaluateAll((opts) => opts.map((o) => (o as HTMLOptionElement).value));
  expect(wsMatchLocations).toEqual(['header', 'query', 'cookie', 'path']);

  await page.getByTestId('traffic-profile-card-nnep-json-api-v1').click();
  await expect(page.getByTestId('tp-ws-mode-notice')).toHaveCount(0);
  await expect(page.getByTestId('tp-req-method')).toBeVisible();
  const httpReqCarriers = await getSelectOptionValues(page, 'tp-req-carrier');
  expect(httpReqCarriers).toContain('form_field');
  expect(httpReqCarriers).toContain('multipart_field');
  await expect(page.getByTestId('tp-resp-carrier-header')).toBeVisible();

  await openGenerator(page);
  await selectWizardRuntime(page, 'java');

  const advBtn = page.getByTestId('javagen-mode-advanced');
  if (await advBtn.isEnabled()) {
    await advBtn.click();
    await expect(page.getByTestId('javagen-component')).toBeVisible();
    await page.getByTestId('javagen-component').selectOption('raw_websocket');

    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-ws-channel-v1');
    const wsOptions = await getSelectOptionValues(page, 'generator-profile-select');
    expect(wsOptions).toContain('nnep-ws-channel-v1');
    expect(wsOptions).not.toContain('nnep-get-header-v1');
    expect(wsOptions).not.toContain('nnep-form-submit-v1');

    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-http-raw-v1');
  }

  expect(consoleErrors).toEqual([]);
});

test('Dubbo Traffic Profile supports logical attachments, random headers, wire preview and persistence', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);
  const client = await createSessionClient(server!.baseURL);

  await page.goto(server!.baseURL);
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  const dubboCard = page.getByTestId('traffic-profile-card-nnep-dubbo-tcp-v1');
  await expect(dubboCard).toBeVisible();
  expect(await getSelectOptionValues(page, 'tp-task-filter-select')).toContain('dubbo-channel');

  await dubboCard.click();
  await expect(page.getByTestId('tp-dubbo-mode-notice')).toBeVisible();
  await expect(page.getByTestId('tp-req-method')).toHaveCount(0);
  await expect(page.getByTestId('tp-req-carrier')).toHaveCount(0);
  await expect(page.getByTestId('tp-dubbo-logical-header-name-0')).toHaveValue('X-Dubbo-Channel');
  await expect(page.getByTestId('tp-dubbo-logical-header-value-0')).toHaveValue('nnep');

  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/traffic-profiles/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('tp-dubbo-preview-btn').click();
  expect((await previewPromise).ok()).toBeTruthy();
  await expect(page.getByTestId('traffic-profile-preview-box')).toBeVisible();
  await expect(page.getByTestId('traffic-preview-request')).toContainText('DUBBO TCP BRIDGE');
  await expect(page.getByTestId('traffic-preview-request')).toContainText(
    'Attachment __nnep_frame:'
  );
  await expect(page.getByTestId('traffic-preview-response')).toContainText('DUBBO TCP RESPONSE');

  await page.getByTestId('tp-library-new-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('Custom Dubbo Bridge');
  await page.getByTestId('tp-library-dialog-protocol-dubbo').click();
  const createPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/traffic-profiles') && r.request().method() === 'POST'
  );
  await page.getByTestId('tp-library-dialog-submit').click();
  const createResp = await createPromise;
  expect(createResp.ok()).toBeTruthy();
  const created = (await createResp.json()).traffic_profile as {
    id: string;
    protocol: string;
  };
  expect(created.protocol).toBe('dubbo');
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);

  await page.getByTestId('tp-dubbo-logical-headers-add').click();
  await page.getByTestId('tp-dubbo-logical-header-name-1').fill('X-Dubbo-Review');
  await page.getByTestId('tp-dubbo-logical-header-value-1').fill('visible-value');
  await page.getByTestId('tp-custom-random-toggle').click();
  await expect(page.getByTestId('tp-custom-random-header')).toHaveValue('1');
  await expect(page.getByTestId('tp-custom-random-query')).toHaveCount(0);
  await expect(page.getByTestId('tp-custom-random-cookie')).toHaveCount(0);

  const savePromise = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/api/traffic-profiles/${encodeURIComponent(created.id)}`) &&
      r.request().method() === 'PATCH'
  );
  await page.getByTestId('tp-library-save-btn').click();
  expect((await savePromise).ok()).toBeTruthy();

  const profilesResp = await client.json<{
    traffic_profiles: Array<{
      id: string;
      protocol: string;
      request: {
        headers?: Record<string, string>;
        match?: Array<{ location: string }>;
        random?: { enabled: boolean; headers: number; query_params: number; cookies: number };
      };
    }>;
  }>('GET', '/api/traffic-profiles');
  const persisted = profilesResp.data.traffic_profiles.find((p) => p.id === created.id);
  expect(persisted?.protocol).toBe('dubbo');
  expect(persisted?.request.headers).toEqual({
    'X-Dubbo-Channel': 'nnep',
    'X-Dubbo-Review': 'visible-value',
  });
  expect(persisted?.request.match?.every((rule) => rule.location === 'header')).toBe(true);
  expect(persisted?.request.random).toMatchObject({ enabled: true, headers: 1 });
  expect(persisted?.request.random?.query_params ?? 0).toBe(0);
  expect(persisted?.request.random?.cookies ?? 0).toBe(0);

  expect(consoleErrors).toEqual([]);
});

test('Traffic Profiles regressions: Generate Script inherits selected profile and empty filter clears stale detail pane', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);

  await page.goto(server!.baseURL);
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  // D-01 / P-02: Generate Script from JSON REST API Envelope inherits nnep-json-api-v1
  await page.getByTestId('traffic-profile-card-nnep-json-api-v1').click();
  await page.getByTestId('tp-open-generator-btn').click();
  await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-json-api-v1');

  // Repeat with Form URL-Encoded Submit to verify subsequent jumps override previous sessionSnapshot
  await page.getByTestId('nav-traffic-profiles').click();
  await page.getByTestId('traffic-profile-card-nnep-form-submit-v1').click();
  await page.getByTestId('tp-open-generator-btn').click();
  await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-form-submit-v1');

  // N-01: Search + category filter with 0 matches hides stale detail and shows empty state
  await page.getByTestId('nav-traffic-profiles').click();
  await page.getByTestId('traffic-profile-card-nnep-json-api-v1').click();
  await page.getByTestId('tp-library-search-input').fill('WebSocket');
  await page.getByTestId('tp-task-filter-select').selectOption('json-api');
  await expect(page.getByTestId('tp-detail-empty-filtered')).toBeVisible();
  await expect(page.getByTestId('tp-detail-header')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});
