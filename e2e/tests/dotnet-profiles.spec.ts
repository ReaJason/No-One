import { test, expect, type Download, type Page } from '@playwright/test';
import fs from 'node:fs';

import {
  flushBrowserTasks,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  ensureScriptOptionsExpanded,
  selectWizardRuntime,
  switchEditSiteTab,
  wizardNext,
} from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;

async function ensureTrafficProfileExpanded(page: Page) {
  const select = page.getByTestId('traffic-profile-select');
  if (!(await select.isVisible().catch(() => false))) {
    await page.getByTestId('toggle-traffic-profile-btn').click();
  }
  await expect(select).toBeVisible();
}

async function optionValues(page: Page, testId: string): Promise<string[]> {
  return page
    .getByTestId(testId)
    .locator('option')
    .evaluateAll((options) => options.map((option) => (option as HTMLOptionElement).value));
}

async function findOptionValueByText(page: Page, testId: string, text: string): Promise<string> {
  return page
    .getByTestId(testId)
    .locator('option')
    .evaluateAll(
      (options, needle) =>
        options.find((option) => (option.textContent || '').includes(needle))?.getAttribute('value') ||
        '',
      text
    );
}

async function readDownload(download: Download): Promise<Buffer> {
  const downloadPath = await download.path();
  if (downloadPath) return fs.readFileSync(downloadPath);
  const stream = await download.createReadStream();
  if (!stream) throw new Error('download stream unavailable');
  const chunks: Buffer[] = [];
  for await (const chunk of stream) {
    chunks.push(Buffer.from(chunk));
  }
  return Buffer.concat(chunks);
}

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-dotnet-profiles-');
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('Dotnet ASPX and ASMX profiles: SOAP auto-selection, filtered templates, generated scripts, and edit stability', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() !== 'error') return;
    consoleErrors.push(msg.text());
  });
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-home')).toBeVisible();

  // Create a second SOAP-compatible custom preset so manual selection can be distinguished from the builtin default.
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await page.getByTestId('traffic-profile-card-nnep-soap-v1').click();
  await page.getByTestId('tp-library-clone-btn').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toBeVisible();
  await page.getByTestId('tp-library-dialog-name').fill('E2E SOAP Clone');
  await page.getByTestId('tp-library-dialog-submit').click();
  await expect(page.getByTestId('tp-library-name-dialog')).toHaveCount(0);
  await expect(page.getByTestId('traffic-profiles-view')).toContainText('E2E SOAP Clone');

  // Create ASMX site and verify the new .NET profile options are available.
  await page.getByTestId('nav-home').click();
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('ASMX SOAP Site');
  await selectWizardRuntime(page, 'dotnet');
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
  await ensureScriptOptionsExpanded(page);
  const dotnetProfileOptionIds = await page
    .getByTestId('script-profile-select')
    .locator('[data-testid^="script-profile-option-"]')
    .evaluateAll((options) =>
      options.map((option) => option.getAttribute('data-testid'))
    );
  expect(dotnetProfileOptionIds).toEqual([
    'script-profile-option-iis-aspx',
    'script-profile-option-aspnet-core',
    'script-profile-option-iis-ashx',
    'script-profile-option-iis-asmx',
  ]);
  await expect(page.getByTestId('script-profile-option-iis-aspx')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('script-profile-option-iis-aspx')).toBeVisible();
  await expect(page.getByTestId('script-profile-option-iis-asmx')).toBeVisible();

  // Selecting ASMX in create mode applies the builtin SOAP 1.1 template.
  await page.getByTestId('script-profile-option-iis-asmx').click();
  await expect(page.getByTestId('script-profile-option-iis-asmx')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await ensureTrafficProfileExpanded(page);
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue('nnep-soap-v1');

  const customSoapId = await findOptionValueByText(
    page,
    'traffic-profile-select',
    'E2E SOAP Clone'
  );
  expect(customSoapId).not.toBe('');
  const asmxProfileOptions = await optionValues(page, 'traffic-profile-select');
  expect(new Set(asmxProfileOptions.filter((value) => value !== ''))).toEqual(
    new Set(['nnep-soap-v1', customSoapId])
  );
  for (const nonSoap of [
    'nnep-http-raw-v1',
    'nnep-json-api-v1',
    'nnep-form-submit-v1',
    'nnep-multipart-upload-v1',
    'nnep-get-header-v1',
    'nnep-ws-channel-v1',
  ]) {
    expect(asmxProfileOptions).not.toContain(nonSoap);
  }

  // Leaving ASMX restores the create-mode template that was active before automatic SOAP selection.
  await page.getByTestId('script-profile-option-iis-aspx').click();
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue('nnep-http-raw-v1');

  await page.getByTestId('script-profile-option-iis-asmx').click();
  await expect(page.getByTestId('script-profile-option-iis-asmx')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue('nnep-soap-v1');

  // A manual SOAP-compatible selection survives ASMX toggles instead of being overwritten or restored.
  await page.getByTestId('traffic-profile-select').selectOption(customSoapId);
  await flushBrowserTasks(page);
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue(customSoapId);
  await page.getByTestId('script-profile-option-iis-aspx').click();
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue(customSoapId);
  await page.getByTestId('script-profile-option-iis-asmx').click();
  await expect(page.getByTestId('script-profile-option-iis-asmx')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue(customSoapId);

  const asmxPreviewPromise = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/scripts/preview') &&
      response.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const asmxPreviewResponse = await asmxPreviewPromise;
  expect(asmxPreviewResponse.ok()).toBeTruthy();
  const asmxPreviewRequest = asmxPreviewResponse.request().postDataJSON();
  expect(asmxPreviewRequest.runtime).toBe('dotnet');
  expect(asmxPreviewRequest.profile).toBe('iis-asmx');
  expect(asmxPreviewRequest.traffic_profile_id).toBe(customSoapId);
  const asmxPreviewData = await asmxPreviewResponse.json();
  expect(asmxPreviewData.script.filename).toBe('noone.asmx');
  await expect(page.getByTestId('create-site-script-panel')).toContainText('noone.asmx');

  const [asmxDownload] = await Promise.all([
    page.waitForEvent('download'),
    page.getByTestId('create-site-download-script').click(),
  ]);
  expect(asmxDownload.suggestedFilename()).toBe('noone.asmx');
  const asmxContent = (await readDownload(asmxDownload)).toString('utf8');
  for (const marker of [
    '<%@ WebService',
    'RuntimeFlags = 16',
    'SoapExtensionAttribute',
    'ProcessCurrentRequest',
    'SOAPAction',
    'http://tempuri.org/Execute',
    'NoOneAsmxService',
  ]) {
    expect(asmxContent).toContain(marker);
  }

  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
  const createAsmxPromise = page.waitForResponse(
    (response) => response.url().endsWith('/api/sites') && response.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createAsmxResponse = await createAsmxPromise;
  expect(createAsmxResponse.status()).toBe(201);
  const asmxSiteId = (await createAsmxResponse.json()).site.id as string;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  const asmxSite = await page.evaluate(async (siteId) => {
    const token = (window as unknown as { __NOONE__?: { token?: string } }).__NOONE__?.token || '';
    const response = await fetch(`/api/sites/${siteId}`, {
      headers: { 'X-NoOne-Token': token },
    });
    return response.json();
  }, asmxSiteId);
  expect(asmxSite.site.traffic_profile?.id).toBe(customSoapId);

  // Generate and download the ASPX Web Forms artifact.
  await page.getByTestId('nav-home').click();
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('ASPX Web Forms Site');
  await selectWizardRuntime(page, 'dotnet');
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
  await ensureScriptOptionsExpanded(page);
  await page.getByTestId('script-profile-option-iis-aspx').click();
  await expect(page.getByTestId('script-profile-option-iis-aspx')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await ensureTrafficProfileExpanded(page);
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue('nnep-http-raw-v1');

  const aspxPreviewPromise = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/scripts/preview') &&
      response.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const aspxPreviewResponse = await aspxPreviewPromise;
  expect(aspxPreviewResponse.ok()).toBeTruthy();
  const aspxPreviewRequest = aspxPreviewResponse.request().postDataJSON();
  expect(aspxPreviewRequest.runtime).toBe('dotnet');
  expect(aspxPreviewRequest.profile).toBe('iis-aspx');
  const aspxPreviewData = await aspxPreviewResponse.json();
  expect(aspxPreviewData.script.filename).toBe('noone.aspx');

  const [aspxDownload] = await Promise.all([
    page.waitForEvent('download'),
    page.getByTestId('create-site-download-script').click(),
  ]);
  expect(aspxDownload.suggestedFilename()).toBe('noone.aspx');
  const aspxContent = (await readDownload(aspxDownload)).toString('utf8');
  for (const marker of [
    '<%@ Page',
    'RuntimeFlags = 8',
    'Page_Load',
    'System.Buffer.BlockCopy',
    'CfgReqMethod',
  ]) {
    expect(aspxContent).toContain(marker);
  }

  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
  const createAspxPromise = page.waitForResponse(
    (response) => response.url().endsWith('/api/sites') && response.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createAspxResponse = await createAspxPromise;
  expect(createAspxResponse.status()).toBe(201);
  const aspxSiteId = (await createAspxResponse.json()).site.id as string;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Editing an existing site must not auto-switch the traffic template to SOAP when ASMX is selected.
  await page.getByTestId('nav-home').click();
  await expect(page.getByTestId(`site-actions-menu-${aspxSiteId}`)).toBeVisible();
  await page.getByTestId(`site-actions-menu-${aspxSiteId}`).click();
  await page.getByTestId(`edit-site-${aspxSiteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  await ensureTrafficProfileExpanded(page);
  const trafficProfileBeforeEdit = await page.getByTestId('traffic-profile-select').inputValue();
  expect(trafficProfileBeforeEdit).toBe('nnep-http-raw-v1');

  await switchEditSiteTab(page, 'script');
  await expect(page.getByTestId('script-profile-select')).toBeVisible();
  const editAsmxPromise = page.waitForResponse(
    (response) =>
      response.url().endsWith(`/api/sites/${aspxSiteId}/script`) &&
      response.request().method() === 'POST'
  );
  await page.getByTestId('script-profile-select').selectOption('iis-asmx');
  const editAsmxResponse = await editAsmxPromise;
  expect(editAsmxResponse.status()).toBe(400);
  await expect.poll(() => consoleErrors.length).toBe(1);
  expect(consoleErrors[0]).toContain('400');
  consoleErrors.length = 0;

  await switchEditSiteTab(page, 'transport');
  await ensureTrafficProfileExpanded(page);
  await expect(page.getByTestId('traffic-profile-select')).toHaveValue(trafficProfileBeforeEdit);
  expect(await page.getByTestId('traffic-profile-select').inputValue()).not.toBe('nnep-soap-v1');

  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
  expect(pageErrors).toEqual([]);
});
