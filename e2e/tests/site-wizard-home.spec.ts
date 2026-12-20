import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

import {
  ensureAdvancedOptionsExpanded,
  switchEditSiteTab,
  wizardNext,
} from './helpers/siteWizard';

const REPO_ROOT = path.resolve(__dirname, '../..');

let serverProc: ChildProcess | null = null;
let workspaceDir = '';
let baseURL = '';

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close();
        reject(new Error('failed to allocate free port'));
        return;
      }
      const { port } = addr;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForServer(url: string, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  let lastError: unknown;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/api/workspace`);
      if (r.ok) return;
    } catch (err) {
      lastError = err;
    }
    await new Promise((res) => setTimeout(res, 150));
  }
  const suffix = lastError instanceof Error ? `: ${lastError.message}` : '';
  throw new Error(`Timed out waiting for NoOne server at ${url}${suffix}`);
}

test.beforeAll(async () => {
  const binPath = path.join(REPO_ROOT, 'bin', 'noone-desktop');
  if (!fs.existsSync(binPath)) {
    execFileSync('go', ['build', '-o', binPath, './cmd/noone-desktop'], {
      cwd: REPO_ROOT,
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'inherit',
    });
  }

  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-wizard-home-e2e-'));
  const port = await getFreePort();
  const mcpPort = await getFreePort();
  baseURL = `http://127.0.0.1:${port}`;

  serverProc = spawn(
    binPath,
    [
      '-headless',
      '-workspace',
      workspaceDir,
      '-http-addr',
      `127.0.0.1:${port}`,
      '-mcp-addr',
      `127.0.0.1:${mcpPort}`,
      '-static-dir',
      path.join(REPO_ROOT, 'frontend', 'dist'),
    ],
    {
      cwd: REPO_ROOT,
      env: { ...process.env, NOONE_LOG_STDERR: '0' },
      stdio: 'pipe',
    }
  );

  await waitForServer(baseURL);
});

test.afterAll(async () => {
  if (serverProc) {
    const proc = serverProc;
    serverProc = null;
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, 2000);
      proc.once('exit', () => {
        clearTimeout(timer);
        resolve();
      });
      proc.kill('SIGTERM');
    });
  }
  if (workspaceDir) {
    fs.rmSync(workspaceDir, { recursive: true, force: true });
  }
});

test('Progressive 4-step site wizard, expandable script preview drawer, onboarding hub & site inspector', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error' && !m.text().includes('502')) {
      consoleErrors.push(m.text());
    }
  });

  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();
  await expect(page.getByTestId('hub-page-title')).toHaveText('Home');
  await expect(page.getByTestId('nav-home')).toBeVisible();
  await expect(page.getByTestId('nav-sites')).toHaveCount(0);

  // Verify Default group page is distinct from Home page
  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId('sites-view')).toBeVisible();
  await expect(page.getByTestId('empty-group-hint')).toBeVisible();
  await expect(page.getByTestId('home-view')).toHaveCount(0);

  // Switch back to Home page
  await page.getByTestId('nav-home').click();
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

  // 1. Standard Home empty-state CTA opens wizard Step 1 where runtime is selected
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('wizard-runtime-card-nodejs').click();
  await expect(page.getByTestId('wizard-runtime-card-nodejs')).toHaveAttribute(
    'aria-checked',
    'true'
  );

  // Hovering an already-selected RadioOption card must preserve its checked primary border & tint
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

  // Step 1 validates site name on Continue (clicking runtime cards does not show premature errors)
  await page.getByTestId('wizard-runtime-card-php').click();
  await expect(page.getByTestId('create-site-name-error')).toHaveCount(0);
  await page.getByTestId('wizard-runtime-card-nodejs').click();
  await expect(page.getByTestId('create-site-name-error')).toHaveCount(0);
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-runtime')).toBeVisible();
  await expect(page.getByTestId('create-site-name-error')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Wizard Node Lab');
  await expect(page.getByTestId('create-site-name-error')).toHaveCount(0);

  // 2. Step 2: Script & Deploy — Builtin requires clicking Generate Artifact and passes selected profile
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
  await expect(page.getByTestId('open-script-preview-drawer-btn')).toHaveCount(0);
  await expect(page.getByTestId('script-preview-drawer')).toHaveCount(0);
  await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
  await expect(page.getByTestId('wizard-inline-deploy-guide')).toHaveCount(0);
  await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();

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

  // Hovering an already-selected default RadioOption must preserve its checked border & tint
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

    // Outline Button in dark mode must apply aria-expanded background and focus-visible ring border
    const prevBtn = page.getByTestId('wizard-prev-btn');
    await page.mouse.move(0, 0);
    const prevBase = await waitTransitions(prevBtn);
    await prevBtn.evaluate((el) => el.setAttribute('aria-expanded', 'true'));
    try {
      const expandedStyle = await waitTransitions(prevBtn);
      expect(expandedStyle.bg).not.toBe(prevBase.bg);
    } finally {
      await prevBtn.evaluate((el) => el.removeAttribute('aria-expanded'));
    }

    await page.keyboard.press('Shift');
    await prevBtn.focus();
    const isFocusVisible = await prevBtn.evaluate((el) => el.matches(':focus-visible'));
    if (isFocusVisible) {
      const focusedStyle = await waitTransitions(prevBtn);
      expect(focusedStyle.border).not.toBe(prevBase.border);
    }
    await prevBtn.evaluate((el) => (el as HTMLElement).blur());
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
  await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();
  await expect(page.getByTestId('wizard-next-btn')).toBeEnabled();

  // 3. Step 3: Connection & Test — Transport fields visible directly (no outer accordion header)
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  await expect(page.getByTestId('toggle-advanced-options-btn')).toHaveCount(0);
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

  // 4. Step 4: Review & jump back to modify preserves state
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
  await expect(page.getByTestId('wizard-panel-review')).toContainText('Wizard Node Lab');
  await expect(page.getByTestId('wizard-panel-review')).toContainText('Node.js');

  await page.getByTestId('review-edit-step-1').click();
  await expect(page.getByTestId('wizard-panel-runtime')).toBeVisible();
  await expect(page.getByTestId('create-site-name')).toHaveValue('Wizard Node Lab');
  await page.getByTestId('wizard-step-4').click();
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();

  // Save site
  const createRespPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createResp = await createRespPromise;
  expect(createResp.status()).toBe(201);
  const createdSiteId = (await createResp.json()).site.id as string;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // 5. Home Dashboard (distinct from Default group page): KPI cards, embedded fleet table & inspector
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('home-kpi-grid')).toBeVisible();
  await expect(page.getByTestId('home-fleet-section')).toBeVisible();
  await expect(page.getByTestId('sites-summary-bar')).toBeVisible();
  await expect(page.getByTestId('sites-filter-pending_deploy')).toContainText('1');
  const runtimeFilterBox = await page.getByTestId('sites-runtime-filter').boundingBox();
  const allFilterBox = await page.getByTestId('sites-filter-all').boundingBox();
  const connectedFilterBox = await page.getByTestId('sites-filter-connected').boundingBox();
  const pendingFilterBox = await page.getByTestId('sites-filter-pending_deploy').boundingBox();
  expect(runtimeFilterBox && allFilterBox && connectedFilterBox && pendingFilterBox).toBeTruthy();
  expect(allFilterBox!.height).toBe(connectedFilterBox!.height);
  expect(allFilterBox!.height).toBe(pendingFilterBox!.height);
  expect(allFilterBox!.height).toBeLessThanOrEqual(runtimeFilterBox!.height);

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

test('Wizard UX guardrails: validation, draft protection, Enter-to-test, back-to-review & rich review summary', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error' && !m.text().includes('502')) {
      consoleErrors.push(m.text());
    }
  });

  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();

  // 1. Step 1 empty Enter triggers inline validation instead of silent no-op
  await expect(page.getByTestId('create-site-test-btn')).toHaveCount(0);
  await page.getByTestId('create-site-name').focus();
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('create-site-name-error')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Guardrail Check Site');
  await expect(page.getByTestId('create-site-name-error')).toHaveCount(0);
  await wizardNext(page);

  // 2. Step 2: Script & traffic options are visible directly (no nested outer dropdown); Manage Library triggers unsaved-changes confirmation
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
  await expect(page.getByTestId('create-site-test-btn')).toHaveCount(0);
  await expect(page.getByTestId('toggle-script-options-btn')).toHaveCount(0);
  await expect(page.getByTestId('create-site-regen-psk')).toHaveCount(0);
  await expect(page.getByTestId('javagen-mode-builtin')).toBeVisible();
  await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
  await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();
  await page.getByTestId('toggle-traffic-profile-btn').click();
  await expect(page.getByTestId('tp-toggle-customize-btn')).toBeVisible();
  await expect(page.getByTestId('tp-delete-custom-btn')).toHaveCount(0);
  await page.getByTestId('tp-open-library-btn').click();
  await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
  await page.getByTestId('site-config-keep-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();

  await page.getByTestId('builtin-generate-btn').click();
  await expect(page.getByTestId('create-site-download-script')).toBeVisible();
  await expect(page.getByTestId('wizard-next-btn')).toBeEnabled();
  await Promise.all([
    page.waitForEvent('download'),
    page.getByTestId('create-site-download-script').click(),
  ]);

  // 3. Step 3: Endpoint protocol validation, footer-left test button, bottom feedback, Enter triggers test instead of skipping
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  const dialogFooter = page.locator('[data-slot="dialog-footer"]');
  await expect(dialogFooter.getByTestId('create-site-test-btn')).toBeVisible();
  const prevBox = await dialogFooter.getByTestId('wizard-prev-btn').boundingBox();
  const testBox = await dialogFooter.getByTestId('create-site-test-btn').boundingBox();
  const nextBox = await dialogFooter.getByTestId('wizard-next-btn').boundingBox();
  expect(prevBox && testBox && nextBox).toBeTruthy();
  expect(prevBox!.x).toBeLessThan(testBox!.x);
  expect(testBox!.x + testBox!.width).toBeLessThan(nextBox!.x);

  await page.getByTestId('create-site-endpoint').fill('127.0.0.1:8080/noone.jsp');
  await expect(page.getByTestId('create-site-endpoint-error')).toBeVisible();
  await expect(page.getByTestId('create-site-test-btn')).toBeDisabled();
  await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();

  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/noone.jsp');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await page.getByTestId('create-site-endpoint').press('Enter');
  await expect(page.getByTestId('create-site-test-error')).toBeVisible({ timeout: 15_000 });
  const queryToggleBox = await page.getByTestId('toggle-custom-query-params-btn').boundingBox();
  const errBox = await page.getByTestId('create-site-test-error').boundingBox();
  expect(queryToggleBox && errBox).toBeTruthy();
  expect(errBox!.y).toBeGreaterThan(queryToggleBox!.y);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  await expect(page.getByTestId('wizard-next-btn')).toContainText(/Continue Anyway|忽略失败/);

  await ensureAdvancedOptionsExpanded(page);
  await page.getByTestId('toggle-custom-headers-btn').click();
  await page.getByTestId('add-custom-header-btn').click();
  await page.getByTestId('custom-header-value-0').fill('secret-only');
  await expect(page.getByTestId('custom-headers-editor-empty-key-error')).toBeVisible();
  await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();
  await page.getByTestId('custom-header-name-0').fill('X-Trace');
  await expect(page.getByTestId('custom-headers-editor-empty-key-error')).toHaveCount(0);
  await expect(page.getByTestId('wizard-next-btn')).toBeEnabled();

  // 4. Step 4: Rich review summary + Back to Review shortcut after Modify
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
  await expect(page.getByTestId('create-site-test-btn')).toHaveCount(0);
  await expect(page.getByTestId('wizard-panel-review')).toContainText('ContractHash');
  await expect(page.getByTestId('wizard-panel-review')).toContainText('X-Trace');

  await page.getByTestId('review-edit-step-1').click();
  await expect(page.getByTestId('wizard-panel-runtime')).toBeVisible();
  await expect(page.getByTestId('wizard-step-4')).toHaveAttribute('data-completed', 'true');
  await expect(page.getByTestId('wizard-back-to-review-btn')).toBeVisible();
  await page.getByTestId('wizard-back-to-review-btn').click();
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();

  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
  await page.getByTestId('site-config-discard-btn').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});

test('Site wizard accepts ws:// and wss:// endpoints with TLS hint and protocol badges', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error' && !m.text().includes('502')) {
      consoleErrors.push(m.text());
    }
  });

  await page.goto(baseURL);

  // 1. Create a ws:// site through the wizard and verify WS badge in sites list.
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('RawWS Plain Site');
  await wizardNext(page);
  await page.getByTestId('builtin-generate-btn').click();
  await expect(page.getByTestId('create-site-download-script')).toBeVisible();
  await wizardNext(page);

  await page.getByTestId('create-site-endpoint').fill('ws://127.0.0.1:8080/ws');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await expect(page.getByTestId('wizard-https-unverified-hint')).toHaveCount(0);
  await expect(page.getByTestId('wizard-next-btn')).toBeEnabled();
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toContainText('Java');
  await expect(page.getByTestId('wizard-panel-review')).not.toContainText('Tomcat');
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
  await expect(page.getByTestId(`site-runtime-${wsSite.id}`).locator('[data-runtime="java"]')).toBeVisible();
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
  await wizardNext(page);
  await page.getByTestId('builtin-generate-btn').click();
  await expect(page.getByTestId('create-site-download-script')).toBeVisible();
  await wizardNext(page);

  await page.getByTestId('create-site-endpoint').fill('wss://127.0.0.1:8443/ws');
  await expect(page.getByTestId('create-site-endpoint-error')).toHaveCount(0);
  await expect(page.getByTestId('wizard-https-unverified-hint')).toBeVisible();
  await page.getByTestId('wizard-https-unverified-hint').getByRole('button').click();
  await expect(page.getByTestId('wizard-https-unverified-hint')).toHaveCount(0);
  await wizardNext(page);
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
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error' && !m.text().includes('502')) {
      consoleErrors.push(m.text());
    }
  });

  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Offline Attention Site');
  await wizardNext(page);
  await page.getByTestId('builtin-generate-btn').click();
  await expect(page.getByTestId('create-site-download-script')).toBeVisible();
  await wizardNext(page);

  await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/offline.jsp');
  await wizardNext(page);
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

  await page.getByTestId('home-kpi-attention').click();
  await expect(page.getByTestId('sites-filter-attention')).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByTestId(`site-row-${offlineSiteId}`)).toBeVisible();

  expect(consoleErrors).toEqual([]);
});
