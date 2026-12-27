import { test, expect, type Page } from '@playwright/test';

import {
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  ensureAdvancedOptionsExpanded,
  openCreateSiteWizard,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;

async function createSiteViaAPI(
  page: Page,
  body: {
    name: string;
    runtime: 'java' | 'dotnet' | 'nodejs' | 'php' | 'asp';
    endpoint: string;
    proxy_mode?: 'direct' | 'external_proxy' | 'site_proxy';
    proxy_site_id?: string;
    proxy_url?: string;
  }
): Promise<{ id: string; name: string }> {
  const created = await page.evaluate(async (payload) => {
    const token =
      document.querySelector('meta[name="noone-token"]')?.getAttribute('content')?.trim() || '';
    const res = await fetch('/api/sites', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        ...(token ? { 'X-NoOne-Token': token } : {}),
      },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      throw new Error(`POST /api/sites failed: ${res.status} ${await res.text()}`);
    }
    const data = (await res.json()) as { site: { id: string; name: string } };
    return data.site;
  }, body);
  return created;
}

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-tunnel-proxy-');
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('Generator .NET target version matrix and Java JDK 8+ performance tier badge', async ({
  page,
}) => {
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-home')).toBeVisible();

  await openGenerator(page);

  // Java runtime: builtin shows Java 5 baseline badge; switching to advanced JDK 8+ shows modern badge when javagen is available.
  await selectWizardRuntime(page, 'java');
  await expect(page.getByTestId('java-tier-badge')).toBeVisible();
  await expect(page.getByTestId('java-tier-badge')).toContainText(/Java 5|AES-128-CTR-HMAC/i);

  const advModeTab = page.getByTestId('javagen-mode-advanced');
  if (await advModeTab.isVisible().catch(() => false)) {
    const isDisabled = await advModeTab.isDisabled().catch(() => true);
    if (!isDisabled) {
      await advModeTab.click();
      await page.getByTestId('javagen-target-jdk').selectOption('8');
      await expect(page.getByTestId('java-tier-badge')).toContainText(/JDK 8\+|AES-128-GCM/i);
      await page.getByTestId('javagen-target-jdk').selectOption('6');
      await expect(page.getByTestId('java-tier-badge')).toContainText(/Java 5|AES-128-CTR-HMAC/i);
    }
  }

  // .NET runtime: verify dotnet-target-version-select validation matrix across aspnet-core and IIS profiles.
  await selectWizardRuntime(page, 'dotnet');
  const dotnetSelect = page.getByTestId('dotnet-target-version-select');
  await expect(dotnetSelect).toBeVisible();

  // Default profile is iis-aspx -> default net35, net8 disabled, net45 enabled.
  await expect(dotnetSelect).toHaveValue('net35');
  await expect(dotnetSelect.locator('option[value="net8"]')).toBeDisabled();
  await expect(dotnetSelect.locator('option[value="net45"]')).toBeEnabled();
  await expect(dotnetSelect.locator('option[value="net35"]')).toBeEnabled();

  // Switch to aspnet-core -> defaults to net8, net45 disabled, net35 enabled.
  await page.getByTestId('script-profile-option-aspnet-core').click();
  await expect(dotnetSelect).toHaveValue('net8');
  await expect(dotnetSelect.locator('option[value="net45"]')).toBeDisabled();
  await expect(dotnetSelect.locator('option[value="net8"]')).toBeEnabled();
  await expect(dotnetSelect.locator('option[value="net35"]')).toBeEnabled();

  const corePreviewPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith('/api/scripts/preview') && resp.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const corePreviewResp = await corePreviewPromise;
  expect(corePreviewResp.ok()).toBeTruthy();
  const corePreviewReq = corePreviewResp.request().postDataJSON() as {
    dotnet_options?: { target_version?: string };
  };
  expect(corePreviewReq.dotnet_options?.target_version).toBe('net8');

  // Switch to iis-ashx -> defaults to net35, net8 disabled, net45 selectable.
  await page.getByTestId('script-profile-option-iis-ashx').click();
  await expect(dotnetSelect).toHaveValue('net35');
  await expect(dotnetSelect.locator('option[value="net8"]')).toBeDisabled();
  await dotnetSelect.selectOption('net45');
  await expect(dotnetSelect).toHaveValue('net45');

  const ashxPreviewPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith('/api/scripts/preview') && resp.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const ashxPreviewResp = await ashxPreviewPromise;
  expect(ashxPreviewResp.ok()).toBeTruthy();
  const ashxPreviewReq = ashxPreviewResp.request().postDataJSON() as {
    dotnet_options?: { target_version?: string };
  };
  expect(ashxPreviewReq.dotnet_options?.target_version).toBe('net45');

  expect(pageErrors).toEqual([]);
});

test('Hub /tunnel-proxies navigation, loopback validation, local proxy CRUD, and workspace tunnel settings', async ({
  page,
}) => {
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-home')).toBeVisible();

  const outletSite = await createSiteViaAPI(page, {
    name: 'E2E Outlet Java',
    runtime: 'java',
    endpoint: 'http://127.0.0.1:19001/entry.jsp',
  });

  // Reload so the hub site list includes the newly created outlet site.
  await page.reload();
  await expect(page.getByTestId('nav-tunnel-proxies')).toBeVisible();

  // Navigate to /tunnel-proxies via sidebar.
  await page.getByTestId('nav-tunnel-proxies').click();
  await expect(page.getByTestId('tunnel-proxies-view')).toBeVisible();
  expect(new URL(page.url()).pathname).toBe('/tunnel-proxies');

  // Verify direct reload on /tunnel-proxies stays on TunnelProxiesView.
  await page.reload();
  await expect(page.getByTestId('tunnel-proxies-view')).toBeVisible();

  // Open create proxy modal and verify listen_host loopback enforcement.
  await page.getByTestId('tunnel-proxies-create-btn').click();
  await expect(page.getByTestId('tunnel-proxy-modal')).toBeVisible();

  await page.getByTestId('tunnel-proxy-name-input').fill('E2E Loopback SOCKS5');
  await page.getByTestId('tunnel-proxy-outlet-select').selectOption(outletSite.id);

  await page.getByTestId('tunnel-proxy-listen-host-input').fill('0.0.0.0');
  await expect(page.getByTestId('tunnel-proxy-listen-host-error')).toBeVisible();
  await expect(page.getByTestId('tunnel-proxy-submit-btn')).toBeDisabled();

  await page.getByTestId('tunnel-proxy-listen-host-input').fill('localhost');
  await expect(page.getByTestId('tunnel-proxy-listen-host-error')).toBeVisible();
  await expect(page.getByTestId('tunnel-proxy-submit-btn')).toBeDisabled();

  await page.getByTestId('tunnel-proxy-listen-host-input').fill('127.0.0.1');
  await expect(page.getByTestId('tunnel-proxy-listen-host-error')).toHaveCount(0);
  await expect(page.getByTestId('tunnel-proxy-auto-assign-port-switch')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('tunnel-proxy-submit-btn')).toBeEnabled();

  const createProxyPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/tunnel-proxies') && resp.request().method() === 'POST'
  );
  await page.getByTestId('tunnel-proxy-submit-btn').click();
  const createProxyResp = await createProxyPromise;
  expect(createProxyResp.ok()).toBeTruthy();

  await expect(page.getByTestId('tunnel-proxy-modal')).toHaveCount(0);
  await expect(page.getByTestId('tunnel-proxies-list')).toContainText('E2E Loopback SOCKS5');

  // Update workspace tunnel_settings via the slide-over drawer and verify persistence.
  await page.getByTestId('tunnel-proxies-settings-btn').click();
  await expect(page.getByTestId('tunnel-settings-drawer')).toBeVisible();
  await page.getByTestId('tunnel-setting-max-hop-depth').fill('3');
  await expect(page.getByTestId('tunnel-settings-unsaved-badge')).toBeVisible();
  const saveSettingsPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/tunnel/settings') && resp.request().method() === 'PUT'
  );
  await page.getByTestId('tunnel-settings-save-btn').click();
  const saveSettingsResp = await saveSettingsPromise;
  expect(saveSettingsResp.ok()).toBeTruthy();

  await page.reload();
  await page.getByTestId('tunnel-proxies-settings-btn').click();
  await expect(page.getByTestId('tunnel-settings-drawer')).toBeVisible();
  await expect(page.getByTestId('tunnel-setting-max-hop-depth')).toHaveValue('3');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('tunnel-settings-drawer')).toHaveCount(0);

  // Delete the created local proxy.
  const deleteBtn = page.locator('[data-testid^="tunnel-proxy-delete-"]').first();
  await deleteBtn.click();
  await expect(page.getByTestId('delete-tunnel-proxy-modal')).toBeVisible();
  const deleteProxyPromise = page.waitForResponse(
    (resp) => resp.url().includes('/api/tunnel-proxies/') && resp.request().method() === 'DELETE'
  );
  await page.getByTestId('confirm-delete-tunnel-proxy-btn').click();
  const deleteProxyResp = await deleteProxyPromise;
  expect(deleteProxyResp.ok()).toBeTruthy();
  await expect(page.getByTestId('tunnel-proxies-empty')).toBeVisible();

  expect(pageErrors).toEqual([]);
});

test('SiteProxyField 3-mode switching, 409 hop-upgrade confirmation, 409 site_in_use_as_proxy block, and SiteTunnelPolicyEditor', async ({
  page,
}) => {
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await page.goto(server!.baseURL);
  await expect(page.getByTestId('nav-home')).toBeVisible();

  const hopSite = await createSiteViaAPI(page, {
    name: 'E2E Upstream Hop',
    runtime: 'nodejs',
    endpoint: 'http://127.0.0.1:19002/hop',
  });
  await createSiteViaAPI(page, {
    name: 'E2E PHP Excluded',
    runtime: 'php',
    endpoint: 'http://127.0.0.1:19003/index.php',
  });

  await page.reload();
  await expect(page.getByTestId('home-fleet-section')).toContainText('E2E Upstream Hop');

  // Open CreateSiteModal -> expand advanced -> exercise 3-mode SiteProxyField.
  await openCreateSiteWizard(page);
  await page.getByTestId('create-site-name').fill('E2E Downstream Target');
  await page.getByTestId('create-site-endpoint').fill('http://10.20.30.40:8080/api');
  await ensureAdvancedOptionsExpanded(page);

  await expect(page.getByTestId('site-proxy-field')).toBeVisible();
  await expect(page.getByTestId('site-proxy-mode-direct')).toHaveAttribute('aria-checked', 'true');

  // Switch to external_proxy mode.
  await page.getByTestId('site-proxy-mode-external_proxy').click();
  await expect(page.getByTestId('create-site-proxy')).toBeVisible();
  await page.getByTestId('create-site-proxy').fill('socks5://127.0.0.1:1080');

  // Switch to site_proxy mode -> PHP site must be excluded, upstream hop site must be selectable.
  await page.getByTestId('site-proxy-mode-site_proxy').click();
  const hopSelect = page.getByTestId('site-proxy-site-select');
  await expect(hopSelect).toBeVisible();
  const optionTexts = await hopSelect.locator('option').allTextContents();
  expect(optionTexts.some((txt) => txt.includes('E2E Upstream Hop'))).toBeTruthy();
  expect(optionTexts.some((txt) => txt.includes('E2E PHP Excluded'))).toBeFalsy();

  await hopSelect.selectOption(hopSite.id);
  await expect(page.getByTestId('site-proxy-chain-preview')).toBeVisible();
  await expect(page.getByTestId(`site-proxy-chain-hop-${hopSite.id}`)).toBeVisible();

  // Trigger draft connection test -> unstaged hop returns 409 tunnel_hop_upgrade_required -> confirm dialog retries with allow_hop_upgrade: true.
  const firstDraftTestPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/sites/test-draft') && resp.request().method() === 'POST'
  );
  await page.getByTestId('create-site-test-btn').click();
  const firstDraftResp = await firstDraftTestPromise;
  if (firstDraftResp.status() === 409) {
    await expect(page.getByTestId('hop-upgrade-confirm-modal')).toBeVisible();
    await expect(page.getByTestId('hop-upgrade-site-list')).toContainText('E2E Upstream Hop');
    const retryDraftPromise = page.waitForResponse(
      (resp) => resp.url().endsWith('/api/sites/test-draft') && resp.request().method() === 'POST'
    );
    await page.getByTestId('hop-upgrade-confirm-btn').click();
    const retryDraftResp = await retryDraftPromise;
    const retryReq = retryDraftResp.request().postDataJSON() as { allow_hop_upgrade?: boolean };
    expect(retryReq.allow_hop_upgrade).toBe(true);
  }

  // Submit downstream site referencing hopSite.
  const createDownstreamPromise = page.waitForResponse(
    (resp) => resp.url().endsWith('/api/sites') && resp.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createDownstreamResp = await createDownstreamPromise;
  expect(createDownstreamResp.ok()).toBeTruthy();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Attempt to delete hopSite -> backend returns 409 site_in_use_as_proxy -> delete-site-in-use-modal lists downstream site.
  await page.getByTestId(`site-actions-menu-${hopSite.id}`).click();
  await page.getByTestId(`delete-site-${hopSite.id}`).click();
  await expect(page.getByTestId('delete-site-modal')).toBeVisible();
  const deleteHopPromise = page.waitForResponse(
    (resp) =>
      resp.url().includes(`/api/sites/${hopSite.id}`) && resp.request().method() === 'DELETE'
  );
  await page.getByTestId('delete-site-confirm-btn').click();
  const deleteHopResp = await deleteHopPromise;
  expect(deleteHopResp.status()).toBe(409);
  await expect(page.getByTestId('delete-site-in-use-modal')).toBeVisible();
  await expect(page.getByTestId('delete-site-in-use-sites')).toContainText('E2E Downstream Target');
  await page.getByTestId('delete-site-in-use-close-btn').click();
  await expect(page.getByTestId('delete-site-in-use-modal')).toHaveCount(0);

  // Edit hopSite -> open Tunnel Policy tab -> configure allowlist rule -> save -> reload -> reset.
  await page.getByTestId(`site-actions-menu-${hopSite.id}`).click();
  await page.getByTestId(`edit-site-${hopSite.id}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await page.getByTestId('edit-site-tab-tunnel').click();
  await expect(page.getByTestId('site-tunnel-policy-editor')).toBeVisible();

  await page.getByTestId('tunnel-policy-mode-select').selectOption('allowlist');
  await page.getByTestId('tunnel-policy-add-rule-btn').click();
  await page.getByTestId('tunnel-policy-rule-target-0').fill('10.0.0.0/8');
  await page.getByTestId('tunnel-policy-rule-ports-0').fill('80,443');

  const savePolicyPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith(`/api/sites/${hopSite.id}/tunnel-policy`) &&
      resp.request().method() === 'PUT'
  );
  await page.getByTestId('tunnel-policy-save-btn').click();
  const savePolicyResp = await savePolicyPromise;
  expect(savePolicyResp.ok()).toBeTruthy();

  const resetPolicyPromise = page.waitForResponse(
    (resp) =>
      resp.url().endsWith(`/api/sites/${hopSite.id}/tunnel-policy`) &&
      resp.request().method() === 'DELETE'
  );
  await page.getByTestId('tunnel-policy-reset-btn').click();
  await page.getByTestId('tunnel-policy-reset-confirm-btn').click();
  const resetPolicyResp = await resetPolicyPromise;
  expect(resetPolicyResp.ok()).toBeTruthy();
  await expect(page.getByTestId('tunnel-policy-mode-select')).toHaveValue('allow_all');

  expect(pageErrors).toEqual([]);
});
