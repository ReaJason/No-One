import { expect, test } from '@playwright/test';

import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
  switchEditSiteTab,
} from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let baseURL = '';

const ignore502 = (text: string) => text.includes('502');

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-wizard-home-e2e-', {
    env: { NOONE_LOG_STDERR: '0' },
  });
  baseURL = server.baseURL;
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('Standalone Generator, single-step CreateSiteModal pairing, onboarding hub & site inspector', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();
  await expect(page.getByTestId('hub-page-title')).toHaveText('Home');
  await expect(page.getByTestId('nav-home')).toBeVisible();
  await expect(page.getByTestId('nav-generator')).toBeVisible();
  await expect(page.getByTestId('nav-sites')).toHaveCount(0);

  // Verify Default group page is distinct from Home page
  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId('sites-view')).toBeVisible();
  await expect(page.getByTestId('empty-group-hint')).toBeVisible();
  await expect(page.getByTestId('home-view')).toHaveCount(0);

  // 1. Standalone Generator: select Node.js + ESM profile, verify password badge, generate artifact & guides
  await openGenerator(page);
  await expect(page.getByTestId('generator-manage-profiles-btn')).toBeVisible();
  await expect(page.getByTestId('generator-profile-select')).toBeVisible();
  await expect(page.getByTestId('generator-profile-password')).toBeVisible();
  await page.getByTestId('wizard-runtime-card-nodejs').click();
  await expect(page.getByTestId('wizard-runtime-card-nodejs')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
  await expect(page.getByTestId('wizard-inline-deploy-guide')).toHaveCount(0);

  const waitTransitions = async (locator: ReturnType<typeof page.locator>) =>
    locator.evaluate(async (el) => {
      await Promise.allSettled(el.getAnimations().map((a) => a.finished));
      const s = getComputedStyle(el);
      return { border: s.borderTopColor, bg: s.backgroundColor };
    });

  await page.mouse.move(0, 0);
  const checkedCardBase = await waitTransitions(page.getByTestId('wizard-runtime-card-nodejs'));
  const uncheckedCardBase = await waitTransitions(page.getByTestId('wizard-runtime-card-php'));
  expect(checkedCardBase.border).not.toBe(uncheckedCardBase.border);
  await page.getByTestId('wizard-runtime-card-nodejs').hover();
  expect(await waitTransitions(page.getByTestId('wizard-runtime-card-nodejs'))).toEqual(
    checkedCardBase
  );

  await page.getByTestId('script-profile-option-esm').click();
  await expect(page.getByTestId('script-profile-option-esm')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(
    page
      .getByTestId('script-profile-option-esm')
      .locator('[data-slot="radio-group-indicator"] > span')
  ).toBeVisible();

  const checkedOptionLabel = page
    .locator('[data-slot="radio-option"]')
    .filter({ has: page.getByTestId('script-profile-option-esm') });
  const uncheckedOptionLabel = page
    .locator('[data-slot="radio-option"]')
    .filter({ has: page.getByTestId('script-profile-option-cjs') });
  await page.mouse.move(0, 0);
  const checkedOptionBase = await waitTransitions(checkedOptionLabel);
  const uncheckedOptionBase = await waitTransitions(uncheckedOptionLabel);
  expect(checkedOptionBase.border).not.toBe(uncheckedOptionBase.border);
  await checkedOptionLabel.hover();
  expect(await waitTransitions(checkedOptionLabel)).toEqual(checkedOptionBase);

  const wasDark = await page.evaluate(() => {
    const prev = document.documentElement.classList.contains('dark');
    document.documentElement.classList.add('dark');
    return prev;
  });
  try {
    await expect
      .poll(async () =>
        page.evaluate(() => {
          const checked = document.querySelector('[data-testid="script-profile-option-esm"]');
          const unchecked = document.querySelector('[data-testid="script-profile-option-cjs"]');
          if (!checked || !unchecked) return null;
          const checkedStyle = getComputedStyle(checked);
          const uncheckedStyle = getComputedStyle(unchecked);
          const dot = checked.querySelector('[data-slot="radio-group-indicator"] > span');
          const dotRect = dot?.getBoundingClientRect();
          return {
            filledPrimary: checkedStyle.backgroundColor === checkedStyle.borderTopColor,
            distinctFromUnchecked: checkedStyle.backgroundColor !== uncheckedStyle.backgroundColor,
            dotVisible: Boolean(dotRect && dotRect.width > 0 && dotRect.height > 0),
          };
        })
      )
      .toEqual({ filledPrimary: true, distinctFromUnchecked: true, dotVisible: true });
  } finally {
    if (!wasDark) {
      await page.evaluate(() => document.documentElement.classList.remove('dark'));
    }
  }

  const genPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const genResp = await genPromise;
  expect(genResp.ok()).toBeTruthy();
  const genBody = await genResp.json();
  expect(genBody.script.profile).toBe('esm');
  expect(genBody.script.filename).toBe('noone-middleware.mjs');
  await expect(page.getByTestId('create-site-script-panel')).toContainText('noone-middleware.mjs');
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
  await expect(page.getByTestId('generator-artifact-code')).toContainText(
    genBody.script.content.split('\n')[0]
  );
  await expect(page.getByTestId('generator-toggle-wrap-btn')).toHaveAttribute(
    'aria-pressed',
    'false'
  );
  await page.getByTestId('generator-toggle-wrap-btn').click();
  await expect(page.getByTestId('generator-toggle-wrap-btn')).toHaveAttribute(
    'aria-pressed',
    'true'
  );
  await page.getByTestId('generator-toggle-wrap-btn').click();
  await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();

  const generatorScrollIsolation = await page.evaluate(async () => {
    const docEl = document.scrollingElement || document.documentElement;
    const configEl = document.querySelector<HTMLElement>(
      '[data-testid="generator-config-scroll"]'
    )!;
    const resultEl = document.querySelector<HTMLElement>(
      '[data-testid="generator-result-scroll"]'
    )!;
    const artifactHeader = document.querySelector<HTMLElement>(
      '[data-testid="generator-artifact-header"]'
    )!;
    const headerTopBefore = artifactHeader.getBoundingClientRect().top;
    resultEl.scrollTop = 120;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const state = {
      docLocked: docEl.scrollHeight <= docEl.clientHeight,
      docScrollTop: docEl.scrollTop,
      configScrollTop: configEl.scrollTop,
      resultScrollTop: resultEl.scrollTop,
      resultCanScroll: resultEl.scrollHeight > resultEl.clientHeight,
      headerTopBefore,
      headerTopAfter: artifactHeader.getBoundingClientRect().top,
    };
    resultEl.scrollTop = 0;
    return state;
  });
  expect(generatorScrollIsolation.docLocked).toBe(true);
  expect(generatorScrollIsolation.docScrollTop).toBe(0);
  expect(generatorScrollIsolation.configScrollTop).toBe(0);
  if (generatorScrollIsolation.resultCanScroll) {
    expect(generatorScrollIsolation.resultScrollTop).toBeGreaterThan(0);
  }
  expect(
    Math.abs(generatorScrollIsolation.headerTopAfter - generatorScrollIsolation.headerTopBefore)
  ).toBeLessThan(1);

  await page.getByTestId('wizard-tab-rollback').click();
  await expect(page.getByTestId('wizard-inline-rollback-guide')).toBeVisible();
  await expect(page.getByTestId('generator-history-toggle-btn')).toContainText('1');

  // 1b. Navigating away to Traffic Profiles and returning preserves active Generator state
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await page.getByTestId('nav-generator').click();
  await expect(page.getByTestId('generator-view')).toBeVisible();
  await expect(page.getByTestId('wizard-runtime-card-nodejs')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
  await expect(page.getByTestId('create-site-script-panel')).toContainText('noone-middleware.mjs');

  // 1c. Full page reload loads persisted SQLite Generation History and restores parameters + artifact
  await page.reload();
  await expect(page.getByTestId('generator-view')).toBeVisible();
  await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
  await expect(page.getByTestId('generator-output-tab-result')).toBeVisible();
  await expect(page.getByTestId('generator-history-toggle-btn')).toContainText('1');
  await expect(
    page.getByTestId('create-site-script-panel').getByTestId('generator-pair-site-btn')
  ).toBeVisible();
  const rightHeaderLayout = await page.evaluate(() => {
    const resultTab = document
      .querySelector('[data-testid="generator-output-tab-result"]')
      ?.getBoundingClientRect();
    const historyTab = document
      .querySelector('[data-testid="generator-history-toggle-btn"]')
      ?.getBoundingClientRect();
    const pairButton = document
      .querySelector('[data-testid="generator-pair-site-btn"]')
      ?.getBoundingClientRect();
    const panel = document
      .querySelector('[data-testid="create-site-script-panel"]')
      ?.getBoundingClientRect();
    if (!resultTab || !historyTab || !pairButton || !panel) return null;
    return {
      resultTop: resultTab.top,
      historyTop: historyTab.top,
      pairTop: pairButton.top,
      pairRight: pairButton.right,
      panelRight: panel.right,
      panelTop: panel.top,
    };
  });
  expect(rightHeaderLayout).not.toBeNull();
  expect(Math.abs(rightHeaderLayout!.resultTop - rightHeaderLayout!.historyTop)).toBeLessThan(4);
  expect(Math.abs(rightHeaderLayout!.pairTop - rightHeaderLayout!.resultTop)).toBeLessThan(8);
  expect(rightHeaderLayout!.pairRight).toBeGreaterThanOrEqual(rightHeaderLayout!.panelRight - 2);
  expect(rightHeaderLayout!.pairTop - rightHeaderLayout!.panelTop).toBeLessThan(40);

  await page.getByTestId('generator-history-toggle-btn').click();
  await expect(page.getByTestId('generator-history-panel')).toBeVisible();
  await expect(page.getByTestId('generator-history-panel')).toContainText('noone-middleware.mjs');
  const historyHeight = await page.evaluate(() => {
    const history = document
      .querySelector('[data-testid="generator-history-panel"]')
      ?.getBoundingClientRect();
    return history?.height ?? 0;
  });
  expect(historyHeight).toBeGreaterThanOrEqual(360);
  await page.locator('[data-testid^="generator-history-item-"]').first().click();
  await expect(page.getByTestId('wizard-runtime-card-nodejs')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('script-profile-option-esm')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
  await expect(page.getByTestId('generator-artifact-code')).toContainText(
    genBody.script.content.split('\n')[0]
  );

  // 2. Pair Site button opens single-step CreateSiteModal in-place over Generator without page jump
  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  expect(page.url()).toContain('tab=generator');
  await expect(page.getByTestId('generator-view')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
  expect(page.url()).toContain('tab=generator');
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();

  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(page.getByTestId('wizard-runtime-card-nodejs')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await expect(page.getByTestId('create-site-profile-select')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-summary')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-password')).toHaveCount(0);
  await page.getByTestId('create-site-name').fill('Wizard Node Lab');

  // Expand Advanced Options to configure proxy presets
  await ensureAdvancedOptionsExpanded(page);
  await expect(page.getByTestId('create-site-proxy')).toBeVisible();
  await expect(page.getByTestId('proxy-presets')).toBeVisible();
  await expect(page.getByTestId('toggle-tls-options-btn')).toBeVisible();
  await expect(page.getByTestId('toggle-custom-headers-btn')).toBeVisible();
  await expect(page.getByTestId('toggle-custom-query-params-btn')).toBeVisible();
  await page.getByTestId('proxy-preset-burp').click();
  await expect(page.getByTestId('create-site-proxy')).toHaveValue('http://127.0.0.1:8080');
  await expect(page.getByTestId('proxy-preset-burp')).toHaveAttribute('aria-pressed', 'true');
  await page.getByTestId('proxy-preset-proxyman').click();
  await expect(page.getByTestId('create-site-proxy')).toHaveValue('http://127.0.0.1:9090');
  await expect(page.getByTestId('proxy-preset-proxyman')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('proxy-preset-burp')).toHaveAttribute('aria-pressed', 'false');
  await page.getByTestId('clear-site-proxy-btn').click();
  await expect(page.getByTestId('create-site-proxy')).toHaveValue('');
  await page.getByTestId('proxy-preset-charles').click();
  await expect(page.getByTestId('create-site-proxy')).toHaveValue('http://127.0.0.1:8888');

  // Save site in one step -> stays on Generator with artifact intact
  const createRespPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createResp = await createRespPromise;
  expect(createResp.status()).toBe(201);
  const createdSite = (await createResp.json()).site as {
    id: string;
    traffic_profile_id: string;
  };
  expect(createdSite.traffic_profile_id).toBe('nnep-http-raw-v1');
  const createdSiteId = createdSite.id;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
  expect(page.url()).toContain('tab=generator');
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();

  // Delete record from Generation History panel and navigate to Home Dashboard
  await page.getByTestId('generator-history-toggle-btn').click();
  await expect(page.getByTestId('generator-history-panel')).toBeVisible();
  await page.locator('[data-testid^="generator-history-delete-"]').first().click();
  await expect(page.getByTestId('generator-history-toggle-btn')).toContainText('0');
  await expect(page.getByTestId('generator-history-empty')).toBeVisible();
  await page.getByTestId('generator-output-tab-result').click();
  await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();

  // 3. Home Dashboard: unified fleet toolbar, status filter bar & inspector
  await page.getByTestId('nav-home').click();
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('home-kpi-grid')).toHaveCount(0);
  await expect(page.getByTestId('home-fleet-section')).toBeVisible();
  await expect(page.getByTestId('sites-summary-bar')).toBeVisible();
  await expect(page.getByTestId('sites-filter-pending_deploy')).toContainText('1');
  const runtimeFilterBox = await page.getByTestId('sites-runtime-filter').boundingBox();
  const allFilterBox = await page.getByTestId('sites-filter-all').boundingBox();
  const connectedFilterBox = await page.getByTestId('sites-filter-connected').boundingBox();
  const pendingFilterBox = await page.getByTestId('sites-filter-pending_deploy').boundingBox();
  expect(runtimeFilterBox && allFilterBox && connectedFilterBox && pendingFilterBox).toBeTruthy();
  expect(Math.abs(allFilterBox!.height - connectedFilterBox!.height)).toBeLessThanOrEqual(1);
  expect(Math.abs(allFilterBox!.height - pendingFilterBox!.height)).toBeLessThanOrEqual(1);
  expect(allFilterBox!.height).toBeLessThanOrEqual(runtimeFilterBox!.height + 1);

  await page.getByTestId(`site-row-${createdSiteId}`).click();
  await expect(page.getByTestId('site-inspector-sheet')).toBeVisible();
  await expect(page.getByTestId('site-inspector-sheet')).toContainText('Wizard Node Lab');
  await expect(page.getByTestId('site-inspector-sheet')).toContainText('http://127.0.0.1:8888');
  await page.getByTestId('inspector-edit-site-btn').click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await expect(page.getByTestId('proxy-presets')).toBeVisible();
  await expect(page.getByTestId('proxy-preset-charles')).toHaveAttribute('aria-pressed', 'true');
  await page.getByTestId('proxy-preset-proxyman').click();
  await expect(page.getByTestId('create-site-proxy')).toHaveValue('http://127.0.0.1:9090');
  const updateRespPromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${createdSiteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('create-site-submit').click();
  const updateResp = await updateRespPromise;
  expect(updateResp.ok()).toBeTruthy();
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);
  await page.getByTestId(`site-row-${createdSiteId}`).click();
  await expect(page.getByTestId('site-inspector-sheet')).toBeVisible();
  await expect(page.getByTestId('site-inspector-sheet')).toContainText('http://127.0.0.1:9090');
  await page.getByTestId('inspector-edit-site-btn').click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await expect(page.getByTestId('proxy-preset-proxyman')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('manage-proxy-presets-btn')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  await expect(page.getByTestId('toggle-tls-options-btn')).toBeVisible();
  await switchEditSiteTab(page, 'script');
  await expect(page.getByTestId('create-site-script-panel')).toBeVisible();
  await expect(page.getByTestId('script-content-box')).toHaveCount(0);
  await expect(page.getByTestId('deploy-guide-box')).toBeVisible();
  await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
  await expect(page.getByTestId('create-site-download-script')).toBeEnabled();
  await switchEditSiteTab(page, 'maintenance');
  await expect(page.getByTestId('edit-site-modal')).toContainText(createdSiteId);

  await page.keyboard.press('Escape');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});

test('CreateSiteModal UX guardrails: validation, draft protection, custom headers & test failure banner', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();

  // 1. Empty submit triggers inline name validation instead of silent no-op
  await page.getByTestId('create-site-submit').click();
  await expect(page.getByTestId('create-site-name-error')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Guardrail Check Site');
  await expect(page.getByTestId('create-site-name-error')).toHaveCount(0);

  // 2. Endpoint protocol validation & inline test error
  await page.getByTestId('create-site-endpoint').fill('127.0.0.1:8080/noone.jsp');
  await expect(page.getByTestId('create-site-endpoint-error')).toBeVisible();
  await expect(page.getByTestId('create-site-test-btn')).toBeDisabled();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();

  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/noone.jsp');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await page.getByTestId('create-site-test-btn').click();
  await expect(page.getByTestId('create-site-test-error')).toBeVisible({ timeout: 15_000 });

  // 3. Collapsible Advanced Options: custom header empty-key guard
  await ensureAdvancedOptionsExpanded(page);
  await page.getByTestId('toggle-custom-headers-btn').click();
  await page.getByTestId('add-custom-header-btn').click();
  await page.getByTestId('custom-header-value-0').fill('secret-only');
  await expect(page.getByTestId('custom-headers-editor-empty-key-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();
  await page.getByTestId('custom-header-name-0').fill('X-Trace');
  await expect(page.getByTestId('custom-headers-editor-empty-key-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();

  // 4. Dirty close triggers unsaved discard confirmation
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
  await page.getByTestId('site-config-keep-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
  await page.getByTestId('site-config-discard-btn').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});

test('CreateSiteModal accepts ws:// and wss:// endpoints with TLS hint and protocol badges', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);

  // 1. Create a ws:// site directly and verify WS auto-selects WS profile & shows WS badge in sites list.
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('RawWS Plain Site');
  await page.getByTestId('create-site-endpoint').fill('ws://127.0.0.1:8080/ws');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await expect(page.getByTestId('wizard-https-unverified-hint')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-select')).toHaveValue('nnep-ws-channel-v1');
  const wsCreatePromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const wsCreateResp = await wsCreatePromise;
  expect(wsCreateResp.status()).toBe(201);
  const wsSite = (await wsCreateResp.json()).site;
  expect(wsSite.protocol).toBe('ws');
  expect(wsSite.tls_mode).toBe('ws');
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  await expect(page.getByTestId(`site-row-${wsSite.id}`)).toBeVisible();
  await expect(page.getByTestId(`site-runtime-${wsSite.id}`)).toHaveText('Java');
  await expect(
    page.getByTestId(`site-runtime-${wsSite.id}`).locator('[data-runtime="java"]')
  ).toBeVisible();
  await expect(page.getByTestId(`site-os-${wsSite.id}`)).toHaveText(/Pending probe|待探测/);
  await expect(page.getByTestId(`site-tls-${wsSite.id}`)).toHaveText('WS');

  await page.getByTestId(`site-row-${wsSite.id}`).click();
  await expect(page.getByTestId('site-inspector-sheet')).toBeVisible();
  await expect(page.getByTestId('site-inspector-sheet')).toContainText('Java');
  await expect(page.getByTestId('site-inspector-sheet')).not.toContainText('Tomcat');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-inspector-sheet')).toHaveCount(0);

  const sitePage = await page.context().newPage();
  await sitePage.goto(`${baseURL}/sites/${wsSite.id}?mode=cached`);
  await expect(sitePage.getByTestId('site-workspace-window')).toBeVisible();
  await expect(sitePage.getByTestId('site-window-runtime')).toHaveText('Java');
  await sitePage.getByTestId('site-connection-trigger').click();
  await expect(sitePage.getByTestId('site-target-runtime')).toHaveText('Java');
  await sitePage.close();

  // 2. Create a wss:// site, verify unverified TLS hint appears and disappears after enabling strict TLS.
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('RawWS Secure Site');
  await page.getByTestId('create-site-endpoint').fill('wss://127.0.0.1:8443/ws');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await expect(page.getByTestId('wizard-https-unverified-hint')).toBeVisible();
  await ensureAdvancedOptionsExpanded(page);
  await page.getByTestId('toggle-tls-options-btn').click();
  await page.getByTestId('create-site-tls-verify').click();
  await expect(page.getByTestId('wizard-https-unverified-hint')).toHaveCount(0);
  const wssCreatePromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const wssCreateResp = await wssCreatePromise;
  expect(wssCreateResp.status()).toBe(201);
  const wssSite = (await wssCreateResp.json()).site;
  expect(wssSite.protocol).toBe('wss');
  expect(wssSite.tls_mode).toBe('wss_strict');
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  await expect(page.getByTestId(`site-row-${wssSite.id}`)).toBeVisible();
  await expect(page.getByTestId(`site-tls-${wssSite.id}`)).toContainText(
    /WSS \(Strict TLS Verify|WSS \(严格TLS校验/
  );

  expect(consoleErrors).toEqual([]);
});

test('Home omits standalone attention card while preserving KPI attention filter', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Offline Attention Site');
  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/offline.jsp');
  const createRespPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createResp = await createRespPromise;
  expect(createResp.status()).toBe(201);
  const offlineSiteId = (await createResp.json()).site.id as string;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  await page.getByTestId('check-all-sites-btn').click();
  await expect(page.getByTestId('sites-filter-attention')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('home-attention-section')).toHaveCount(0);
  await expect(page.getByTestId('home-kpi-attention')).toHaveCount(0);

  await page.getByTestId('sites-filter-attention').click();
  await expect(page.getByTestId('sites-filter-attention')).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByTestId(`site-row-${offlineSiteId}`)).toBeVisible();

  expect(consoleErrors).toEqual([]);
});

test('Dubbo site wizard normalizes registry URLs and constrains create/edit options by protocol', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });
  const client = await createSessionClient(baseURL);

  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Dubbo Native Lab');
  await selectWizardRuntime(page, 'php');
  await page
    .getByTestId('create-site-endpoint')
    .fill('dubbo://10.0.0.1:20880/com.example.DemoService?version=1.0.0&group=blue');

  await expect(page.getByTestId('create-site-endpoint-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();
  await expect(page.getByTestId('create-site-endpoint-normalize')).toBeVisible();
  await page.getByTestId('create-site-endpoint-normalize').click();
  await expect(page.getByTestId('create-site-endpoint')).toHaveValue('dubbo://10.0.0.1:20880');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-configuration-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();

  await page.getByTestId('create-site-endpoint').fill('dubbo://operator@10.0.0.1:20880');
  await expect(page.getByTestId('create-site-endpoint-error')).toBeVisible();
  await expect(page.getByTestId('create-site-endpoint-normalize')).toHaveCount(0);
  await page.getByTestId('create-site-endpoint').fill('dubbo://10.0.0.1:20880');
  await selectWizardRuntime(page, 'java');
  await expect(page.getByTestId('create-site-configuration-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-profile-select')).toHaveValue('nnep-dubbo-tcp-v1');
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();

  const createPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createResp = await createPromise;
  expect(createResp.status()).toBe(201);
  const site = (await createResp.json()).site as {
    id: string;
    endpoint: string;
    traffic_profile_id: string;
  };
  expect(site.endpoint).toBe('dubbo://10.0.0.1:20880');
  expect(site.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
  await expect(page.getByTestId(`site-tls-${site.id}`)).toHaveText('DUBBO');

  const siteResp = await client.json<{
    sites: Array<{ id: string; traffic_profile?: { id?: string } }>;
  }>('GET', '/api/sites');
  expect(siteResp.data.sites.find((item) => item.id === site.id)?.traffic_profile?.id).toBe(
    'nnep-dubbo-tcp-v1'
  );

  await page.getByTestId(`site-actions-menu-${site.id}`).click();
  await page.getByTestId(`edit-site-${site.id}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await switchEditSiteTab(page, 'transport');
  await expect(page.getByTestId('toggle-tls-options-btn')).toHaveCount(0);
  await expect(page.getByTestId('toggle-custom-headers-btn')).toBeVisible();
  await expect(page.getByTestId('toggle-custom-query-params-btn')).toHaveCount(0);

  await switchEditSiteTab(page, 'tunnel');
  await expect(page.getByTestId('edit-site-modal')).toContainText(
    /single RPC|单次 RPC|persistent tunnel|持久隧道/i
  );

  await switchEditSiteTab(page, 'connection');
  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:8080/nnep.jsp');
  await expect(page.getByTestId('create-site-configuration-error')).toBeVisible();
  await expect(page.getByTestId('create-site-submit')).toBeDisabled();
  await page
    .getByTestId('create-site-endpoint')
    .fill('dubbo://10.0.0.1:20880/com.example.DemoService?version=1.0.0');
  await page.getByTestId('create-site-endpoint-normalize').click();
  await expect(page.getByTestId('create-site-endpoint')).toHaveValue('dubbo://10.0.0.1:20880');
  await expect(page.getByTestId('create-site-configuration-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();

  const updatePromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${site.id}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('create-site-submit').click();
  const updateResp = await updatePromise;
  expect(updateResp.ok()).toBeTruthy();
  const updateReq = updateResp.request().postDataJSON() as { endpoint?: string };
  expect(updateReq.endpoint).toBe('dubbo://10.0.0.1:20880');
  const updateBody = (await updateResp.json()) as { site: { endpoint: string } };
  expect(updateBody.site.endpoint).toBe('dubbo://10.0.0.1:20880');
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);
  await expect(page.getByTestId(`site-row-${site.id}`)).toContainText('dubbo://10.0.0.1:20880');

  const persistedSites = await client.json<{
    sites: Array<{ id: string; endpoint: string }>;
  }>('GET', '/api/sites');
  expect(persistedSites.data.sites.find((item) => item.id === site.id)?.endpoint).toBe(
    'dubbo://10.0.0.1:20880'
  );

  // Converting an existing HTTP site with custom query params to dubbo:// clears query params instead of deadlocking
  const httpWithQuery = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
    name: 'HTTP Query To Dubbo',
    runtime: 'java',
    endpoint: 'http://127.0.0.1:8080/noone.jsp',
    traffic_profile_id: 'nnep-http-raw-v1',
    custom_query_params: { legacy_gate: 'http-only' },
  });
  expect(httpWithQuery.status).toBe(201);
  const migratedSiteId = httpWithQuery.data.site.id;

  await page.reload();
  await expect(page.getByTestId(`site-row-${migratedSiteId}`)).toBeVisible();
  await page.getByTestId(`site-actions-menu-${migratedSiteId}`).click();
  const detailPromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${migratedSiteId}`) && r.request().method() === 'GET'
  );
  await page.getByTestId(`edit-site-${migratedSiteId}`).click();
  expect((await detailPromise).ok()).toBeTruthy();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();

  await switchEditSiteTab(page, 'transport');
  await expect(page.getByTestId('custom-query-param-name-0')).toHaveValue('legacy_gate');
  await expect(page.getByTestId('custom-query-param-value-0')).toHaveValue('http-only');

  await switchEditSiteTab(page, 'connection');
  await page.getByTestId('create-site-endpoint').fill('dubbo://127.0.0.1:20880');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);

  await switchEditSiteTab(page, 'transport');
  await expect(page.getByTestId('toggle-tls-options-btn')).toHaveCount(0);
  await expect(page.getByTestId('toggle-custom-query-params-btn')).toHaveCount(0);
  const tpToggle = page.getByTestId('toggle-traffic-profile-btn');
  if ((await tpToggle.getAttribute('aria-expanded')) !== 'true') {
    await tpToggle.click();
  }
  await page.getByTestId('traffic-profile-select').selectOption('nnep-dubbo-tcp-v1');

  await switchEditSiteTab(page, 'connection');
  await expect(page.getByTestId('create-site-configuration-error')).toHaveCount(0);
  await expect(page.getByTestId('create-site-submit')).toBeEnabled();

  const patchPromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${migratedSiteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('create-site-submit').click();
  const patchResp = await patchPromise;
  expect(patchResp.ok()).toBeTruthy();
  const patchReq = patchResp.request().postDataJSON() as {
    endpoint?: string;
    custom_query_params?: Record<string, string>;
  };
  expect(patchReq.endpoint).toBe('dubbo://127.0.0.1:20880');
  expect(patchReq.custom_query_params).toEqual({});
  const patchBody = (await patchResp.json()) as {
    site: {
      endpoint: string;
      traffic_profile_id: string;
      custom_query_params?: Record<string, string>;
    };
  };
  expect(patchBody.site.endpoint).toBe('dubbo://127.0.0.1:20880');
  expect(patchBody.site.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
  expect(patchBody.site.custom_query_params ?? {}).toEqual({});
  await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});
