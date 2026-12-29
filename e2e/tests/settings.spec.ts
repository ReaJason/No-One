import { expect, test } from '@playwright/test';
import crypto from 'node:crypto';
import http from 'node:http';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  openCreateSiteWizard,
  selectWizardRuntime,
} from './helpers/siteWizard';

test.describe('Settings Layout, Appearance, Transfers, Workspace & About E2E', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-settings-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('top-right removes GitHub/locale/theme controls and Settings renders two-column layout with Appearance and About', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await expect(page.getByTestId('github-link')).toHaveCount(0);
    await expect(page.getByTestId('locale-switcher')).toHaveCount(0);
    await expect(page.getByTestId('theme-switcher')).toHaveCount(0);
    await expect(page.getByTestId('header-settings-btn')).toHaveCount(0);

    const footerSettings = page.locator(
      '[data-slot="sidebar-footer"] [data-testid="nav-settings"]'
    );
    await expect(footerSettings).toBeVisible();
    await footerSettings.click();
    await expect(page.getByTestId('settings-view')).toBeVisible();
    await expect(footerSettings).toHaveAttribute('aria-current', 'page');
    await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();

    const tabsBox = (await page.getByTestId('settings-tabs').boundingBox())!;
    const tabIds = [
      'appearance',
      'opsec',
      'transfers',
      'proxy_presets',
      'process_tags',
      'portscan',
      'workspace',
      'about',
    ] as const;
    for (const id of tabIds) {
      const tabBtn = page.getByTestId(`settings-tab-${id}`);
      await tabBtn.click();
      await expect(tabBtn).toHaveAttribute('aria-current', 'true');
      const pane = page.getByTestId(`settings-pane-${id}`);
      await expect(pane).toBeVisible();
      const paneBox = (await pane.boundingBox())!;
      expect(paneBox.x).toBeGreaterThanOrEqual(tabsBox.x + tabsBox.width);
    }

    const githubLink = page.getByTestId('github-link');
    await expect(githubLink).toBeVisible();
    await expect(githubLink).toHaveAttribute('href', 'https://github.com/ReaJason/No-One');

    await page.getByTestId('settings-tab-appearance').click();
    await expect(page.getByTestId('locale-switcher')).toBeVisible();
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale-mode', 'system');
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'en');
    await expect(page.getByTestId('locale-option-system')).toBeVisible();
    await expect(page.getByTestId('theme-switcher')).toBeVisible();

    await page.getByTestId('locale-option-zh').click();
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale-mode', 'zh');
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');
    await expect(page.getByTestId('hub-page-title')).toHaveText('设置');
    await expect(page.getByTestId('settings-tab-appearance')).toContainText('外观');
    await expect(page.getByTestId('settings-tab-about')).toContainText('关于');

    await page.getByTestId('settings-tab-transfers').click();
    await expect(page.getByTestId('settings-pane-transfers')).toBeVisible();
    const zhTypography = await page.evaluate(() =>
      Array.from(document.querySelectorAll('[data-testid="settings-pane-transfers"] p')).map(
        (el) => {
          const cs = getComputedStyle(el);
          return {
            textAlign: cs.textAlign,
            maxInlineSize: cs.maxInlineSize,
            fontFamily: cs.fontFamily,
          };
        }
      )
    );
    expect(zhTypography.length).toBeGreaterThan(0);
    for (const item of zhTypography) {
      expect(item.textAlign).not.toBe('justify');
      expect(item.maxInlineSize).toBe('none');
      expect(item.fontFamily).toContain('PingFang SC');
    }
    await page.getByTestId('settings-tab-appearance').click();

    await page.getByTestId('locale-option-en').click();
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale-mode', 'en');
    await expect(page.getByTestId('hub-page-title')).toHaveText('Settings');
    await page.getByTestId('locale-option-system').click();
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale-mode', 'system');
    await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'en');

    await page.getByTestId('theme-option-dark').click();
    await expect(page.locator('html')).toHaveClass(/dark/);
    await expect(page.getByTestId('theme-card-dark')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('theme-card-dark-in-use')).toBeVisible();

    await page.getByTestId('theme-card-light').click();
    await expect(page.locator('html')).not.toHaveClass(/dark/);
    await expect(page.getByTestId('theme-switcher')).toHaveAttribute('data-theme-mode', 'light');
    await expect(page.getByTestId('theme-card-light')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('theme-card-light-in-use')).toBeVisible();

    await page.getByTestId('theme-option-system').click();
    await expect(page.getByTestId('theme-switcher')).toHaveAttribute('data-theme-mode', 'system');

    await expect(page.locator('html')).toHaveAttribute('data-accent', 'green');
    await expect(page.getByTestId('accent-option-green')).toHaveAttribute('aria-checked', 'true');
    await expect(page.getByTestId('appearance-interface-font')).toHaveValue('IBM Plex Sans');
    await expect(page.getByTestId('appearance-mono-font')).toHaveValue('system');

    const uiFontOptions = await page
      .getByTestId('appearance-interface-font')
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    const monoFontOptions = await page
      .getByTestId('appearance-mono-font')
      .locator('option')
      .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
    expect(uiFontOptions.slice(0, 2)).toEqual(['IBM Plex Sans', 'system']);
    expect(uiFontOptions).not.toContain('SF Pro Text');
    expect(monoFontOptions[0]).toBe('system');
    expect(monoFontOptions).not.toContain('SF Mono');

    await page.getByTestId('accent-option-purple').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'purple');
    await expect(page.getByTestId('accent-option-purple')).toHaveAttribute('aria-checked', 'true');
    await page.getByTestId('accent-option-purple').focus();
    await page.keyboard.press('ArrowRight');
    await expect(page.locator('html')).not.toHaveAttribute('data-accent', 'purple');

    await page.getByTestId('accent-option-custom').click();
    await expect(page.getByTestId('accent-color-popover')).toBeVisible();
    const firstPaletteDot = page
      .getByTestId('accent-color-popover')
      .locator('[data-testid^="accent-palette-"]')
      .first();
    await firstPaletteDot.click();
    await expect(page.getByTestId('accent-color-popover')).toHaveCount(0);
    await expect(page.getByTestId('accent-option-custom')).toHaveAttribute('aria-pressed', 'true');

    await page.getByTestId('accent-option-custom').click();
    await page.getByTestId('accent-custom-hex-input').fill('#e11d48');
    await page.getByTestId('accent-custom-apply-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', '#e11d48');
    await expect(page.getByTestId('accent-option-custom')).toHaveAttribute('aria-pressed', 'true');

    await page.getByTestId('appearance-interface-font').selectOption('system');
    const chosenMonoFont = monoFontOptions.find((f) => f !== 'system') ?? 'system';
    await page.getByTestId('appearance-mono-font').selectOption(chosenMonoFont);

    const iconBefore = (await page
      .getByTestId('settings-tab-appearance')
      .locator('svg')
      .boundingBox())!;

    await page.getByTestId('text-size-option-125').click();
    await expect(page.getByTestId('appearance-text-size')).toHaveAttribute('data-text-size', '125');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', '125');

    const iconAfter = (await page
      .getByTestId('settings-tab-appearance')
      .locator('svg')
      .boundingBox())!;
    expect(iconAfter.width).toBeGreaterThan(iconBefore.width * 1.15);

    await page.getByTestId('appearance-log-font-size').fill('15');
    await expect(page.getByTestId('appearance-log-font-size-value')).toHaveText('15px');

    const domAppearance = await page.evaluate(() => ({
      accent: document.documentElement.dataset.accent,
      primaryVar: document.documentElement.style.getPropertyValue('--primary'),
      textSize: document.documentElement.dataset.textSize,
      uiFont: document.documentElement.style.getPropertyValue('--noone-ui-font'),
      monoFont: document.documentElement.style.getPropertyValue('--noone-mono-font'),
      cssZoom: document.documentElement.style.zoom,
      logFontSize: document.documentElement.style.getPropertyValue('--noone-log-font-size'),
    }));
    expect(domAppearance.accent).toBe('#e11d48');
    expect(domAppearance.primaryVar).toMatch(/^#[0-9a-f]{6}$/);
    expect(domAppearance.textSize).toBe('125');
    expect(domAppearance.uiFont).toContain('system-ui');
    expect(domAppearance.uiFont).not.toContain('IBM Plex Sans');
    if (chosenMonoFont !== 'system') {
      expect(domAppearance.monoFont).toContain(chosenMonoFont);
    }
    expect(domAppearance.cssZoom).toBe('1.25');
    expect(domAppearance.logFontSize).toBe('15px');

    const tabsBefore = (await page.getByTestId('settings-tabs').boundingBox())!;
    const scrolled = await page.evaluate(() => {
      const body = document.querySelector<HTMLElement>('[data-testid="settings-body"]');
      if (!body) return 0;
      body.scrollTop = 180;
      return body.scrollTop;
    });
    expect(scrolled).toBeGreaterThan(20);
    const tabsAfter = (await page.getByTestId('settings-tabs').boundingBox())!;
    expect(Math.abs(tabsAfter.y - tabsBefore.y)).toBeLessThanOrEqual(1);

    await page.getByTestId('appearance-reset-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'green');
    await expect(page.getByTestId('appearance-interface-font')).toHaveValue('IBM Plex Sans');
    await expect(page.getByTestId('appearance-mono-font')).toHaveValue('system');
    await expect(page.getByTestId('appearance-text-size')).toHaveAttribute('data-text-size', '100');
    await expect(page.getByTestId('appearance-log-font-size-value')).toHaveText('11px');

    expect(consoleErrors).toEqual([]);
  });

  test('manages Transfers, Risk Port presets, and Local Data settings with SQLite persistence', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=transfers`);
    await expect(page.getByTestId('settings-pane-transfers')).toBeVisible();

    await page.getByTestId('settings-xfer-chunk-preset-512').click();
    await expect(page.getByTestId('settings-xfer-chunk-input')).toHaveValue('512');
    await page.getByTestId('settings-xfer-retries-preset-5').click();
    await expect(page.getByTestId('settings-xfer-retries-input')).toHaveValue('5');
    await page.getByTestId('settings-xfer-checksum-md5').click();
    const stored = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('noone-file-transfer-settings') || '{}')
    );
    expect(stored.chunkSizeKiB).toBe(512);
    expect(stored.chunkMaxRetries).toBe(5);
    expect(stored.checksumAlgorithm).toBe('md5');

    await page.getByTestId('settings-xfer-retries-preset-0').click();
    await expect(page.getByTestId('settings-xfer-retries-input')).toHaveValue('0');
    const storedDisabled = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('noone-file-transfer-settings') || '{}')
    );
    expect(storedDisabled.chunkMaxRetries).toBe(0);

    await expect(page.getByTestId('settings-xfer-advanced-body')).toBeVisible();
    await page.getByTestId('settings-xfer-chunk-mode-random').click();
    await page.getByTestId('settings-xfer-range-preset-16-64').click();
    await page.getByTestId('settings-xfer-delay-switch').click();
    await page.getByTestId('settings-xfer-min-delay-input').fill('15');
    await page.getByTestId('settings-xfer-max-delay-input').fill('45');
    await page.getByTestId('settings-xfer-staging-target').click();
    await page.getByTestId('settings-xfer-verify-per-chunk').click();
    await page.getByTestId('settings-xfer-retry-jitter').click();

    const storedEnhanced = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('noone-file-transfer-settings') || '{}')
    );
    expect(storedEnhanced.randomChunkSize).toBe(true);
    expect(storedEnhanced.minChunkSizeKiB).toBe(16);
    expect(storedEnhanced.maxChunkSizeKiB).toBe(64);
    expect(storedEnhanced.delayEnabled).toBe(true);
    expect(storedEnhanced.minDelayMs).toBe(15);
    expect(storedEnhanced.maxDelayMs).toBe(45);
    expect(storedEnhanced.remoteStagingMode).toBe('target_dir');
    expect(storedEnhanced.verifyPerChunk).toBe(true);
    expect(storedEnhanced.retryBackoffJitter).toBe(false);

    await page.getByTestId('settings-xfer-reset-btn').click();
    await expect(page.getByTestId('settings-xfer-chunk-input')).toHaveValue('256');
    await expect(page.getByTestId('settings-xfer-retries-input')).toHaveValue('3');
    await expect(page.getByTestId('settings-xfer-delay-switch')).toHaveAttribute(
      'aria-checked',
      'false'
    );
    const storedReset = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('noone-file-transfer-settings') || '{}')
    );
    expect(storedReset.delayEnabled).toBe(false);
    expect(storedReset.randomChunkSize).toBe(false);
    expect(storedReset.verifyPerChunk).toBe(false);
    expect(storedReset.remoteStagingMode).toBe('system_tmp');

    await page.getByTestId('settings-tab-portscan').click();
    await expect(page.getByTestId('settings-portscan-list')).toBeVisible();
    await expect(page.getByTestId('settings-portscan-preset-database')).toBeVisible();

    await page.getByTestId('settings-portscan-new-btn').click();
    await expect(page.getByTestId('portscan-preset-dialog')).toBeVisible();
    await page.getByTestId('portscan-preset-name-input').fill('Custom Ops');
    await page.getByTestId('portscan-preset-risk-critical').click();
    await page.getByTestId('portscan-preset-ports-input').fill('8443, 9090-9091');
    await page.getByTestId('portscan-preset-desc-input').fill('Internal ops ports');
    await page.getByTestId('portscan-preset-save-btn').click();
    await expect(page.getByTestId('portscan-preset-dialog')).toHaveCount(0);
    await expect(page.getByTestId('settings-portscan-list')).toContainText('Custom Ops');
    await expect(page.getByTestId('settings-portscan-list')).toContainText('9091');

    await page.getByTestId('settings-portscan-edit-database').click();
    await expect(page.getByTestId('portscan-preset-dialog')).toBeVisible();
    await page.getByTestId('portscan-preset-name-input').fill('Core DBs');
    await page.getByTestId('portscan-preset-ports-input').fill('3306, 6379, 6380');
    await page.getByTestId('portscan-preset-save-btn').click();
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('Core DBs');
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('6380');

    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=portscan`);
    await expect(page.getByTestId('settings-pane-portscan')).toBeVisible();
    await expect(page.getByTestId('settings-portscan-list')).toContainText('Custom Ops');
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('Core DBs');

    await page.getByTestId('settings-portscan-reset-btn').click();
    await page.getByTestId('portscan-preset-reset-confirm-btn').click();
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText(
      'Database & Cache'
    );
    await expect(page.getByTestId('settings-portscan-list')).toContainText('Custom Ops');

    const customDeleteBtn = page
      .locator('[data-testid^="settings-portscan-delete-preset_"]')
      .first();
    await customDeleteBtn.click();
    await page.getByTestId('portscan-preset-delete-confirm-btn').click();
    await expect(page.getByTestId('settings-portscan-list')).not.toContainText('Custom Ops');

    await expect(page.getByTestId('nav-local')).toContainText('Audit Log');
    await expect(page.getByTestId('settings-tab-workspace')).toHaveText('Local Data');
    await page.getByTestId('settings-tab-workspace').click();
    await expect(page.getByTestId('settings-ws-dir')).toContainText(server.workspaceDir);
    await expect(page.getByTestId('settings-ws-db-path')).toBeVisible();
    await expect(page.getByTestId('settings-ws-downloads-dir')).toBeVisible();
    await expect(page.getByTestId('settings-export-db-btn')).toBeVisible();
    await expect(page.getByTestId('settings-open-mcp-btn')).toHaveCount(0);
    await expect(page.getByTestId('settings-open-local-btn')).toHaveCount(0);
    await page.getByTestId('nav-local').click();
    await expect(page.getByTestId('local-data-view')).toBeVisible();
    await expect(page.getByTestId('hub-page-title')).toHaveText('Audit Log');
    await expect(page.getByTestId('export-db-btn')).toHaveCount(0);
    await expect(page.getByTestId('ws-dir')).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  });

  test('manages custom proxy presets in Settings, persists across reload, and applies them in site connection settings', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=proxy_presets`);
    await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
    await expect(page.getByTestId('proxy-preset-item-burp')).toContainText('http://127.0.0.1:8080');
    await expect(page.getByTestId('proxy-preset-item-proxyman')).toContainText(
      'http://127.0.0.1:9090'
    );
    await expect(page.getByTestId('proxy-presets-reset-btn')).toBeDisabled();

    // Reject inline credentials in shared presets and add a custom SOCKS5h preset
    await page.getByTestId('proxy-presets-add-btn').click();
    await expect(page.getByTestId('proxy-presets-editor-form')).toBeVisible();
    await page.getByTestId('proxy-presets-input-name').fill('Corp Lab');
    await page.getByTestId('proxy-presets-input-url').fill('http://ops:secret@10.10.0.5:8080');
    await expect(page.getByTestId('proxy-presets-url-error')).toBeVisible();
    await expect(page.getByTestId('proxy-presets-save-btn')).toBeDisabled();

    await page.getByTestId('proxy-presets-input-url').fill('socks5h://10.10.0.5:1080');
    await expect(page.getByTestId('proxy-presets-url-error')).toHaveCount(0);
    await expect(page.getByTestId('proxy-presets-save-btn')).toBeEnabled();
    await page.getByTestId('proxy-presets-save-btn').click();
    await expect(page.getByTestId('proxy-presets-editor-form')).toHaveCount(0);
    await expect(page.getByTestId('settings-pane-proxy_presets')).toContainText('Corp Lab');
    await expect(page.getByTestId('settings-pane-proxy_presets')).toContainText(
      'socks5h://10.10.0.5:1080'
    );
    await expect(page.getByTestId('proxy-presets-reset-btn')).toBeEnabled();

    // Edit built-in Burp port to custom local port and verify persistence across reload
    await page.getByTestId('proxy-preset-edit-burp').click();
    await page.getByTestId('proxy-presets-input-url').fill('http://127.0.0.1:8081');
    await page.getByTestId('proxy-presets-save-btn').click();
    await expect(page.getByTestId('proxy-preset-item-burp')).toContainText('http://127.0.0.1:8081');

    await page.reload();
    await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
    await expect(page.getByTestId('settings-pane-proxy_presets')).toContainText('Corp Lab');
    await expect(page.getByTestId('proxy-preset-item-burp')).toContainText('http://127.0.0.1:8081');

    await page.getByTestId('nav-home').click();
    await openCreateSiteWizard(page);
    await selectWizardRuntime(page, 'php');
    await page.getByTestId('create-site-name').fill('Custom Proxy Lab');
    await ensureAdvancedOptionsExpanded(page);
    await expect(page.getByTestId('proxy-presets')).toBeVisible();

    const customPresetBtn = page.getByTestId('proxy-presets').getByRole('button', {
      name: /Corp Lab/,
    });
    await expect(customPresetBtn).toBeVisible();
    await customPresetBtn.click();
    await expect(page.getByTestId('create-site-proxy')).toHaveValue('socks5h://10.10.0.5:1080');
    await expect(customPresetBtn).toHaveAttribute('aria-pressed', 'true');

    await page.getByTestId('proxy-preset-burp').click();
    await expect(page.getByTestId('create-site-proxy')).toHaveValue('http://127.0.0.1:8081');

    // Jump directly to Settings -> Proxy Presets via Manage presets link (confirm discard unsaved wizard)
    await page.getByTestId('manage-proxy-presets-btn').click();
    await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
    await page.getByTestId('site-config-discard-btn').click();
    await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();

    // Restore defaults and verify Burp returns to :8080 and Corp Lab is removed
    await page.getByTestId('proxy-presets-reset-btn').click();
    await expect(page.getByTestId('proxy-preset-item-burp')).toContainText('http://127.0.0.1:8080');
    await expect(page.getByTestId('settings-pane-proxy_presets')).not.toContainText('Corp Lab');
    await expect(page.getByTestId('proxy-presets-reset-btn')).toBeDisabled();

    expect(consoleErrors).toEqual([]);
  });

  test('merges non-conflicting proxy preset edits and prompts on same-field conflicts across two windows', async ({
    context,
    page,
  }) => {
    const consoleErrors: string[] = [];
    const attachErrorListeners = (p: typeof page) => {
      p.on('pageerror', (e) => consoleErrors.push(e.message));
      p.on('console', (m) => {
        if (m.type() === 'error') consoleErrors.push(m.text());
      });
    };

    const page2 = await context.newPage();
    attachErrorListeners(page);
    attachErrorListeners(page2);

    try {
      const targetUrl = `${server.baseURL}/?tab=settings&settingsTab=proxy_presets`;
      await page.setViewportSize({ width: 1280, height: 800 });
      await page2.setViewportSize({ width: 1280, height: 800 });
      await Promise.all([page.goto(targetUrl), page2.goto(targetUrl)]);
      await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
      await expect(page2.getByTestId('settings-pane-proxy_presets')).toBeVisible();

      // 1. Non-conflicting edits: Window 1 edits name, Window 2 edits URL and saves, Window 1 saves
      await page.getByTestId('proxy-preset-edit-burp').click();
      await page.getByTestId('proxy-presets-input-name').fill('Burp Lab');

      await page2.getByTestId('proxy-preset-edit-burp').click();
      await page2.getByTestId('proxy-presets-input-url').fill('http://127.0.0.1:8081');
      await page2.getByTestId('proxy-presets-save-btn').click();

      await expect(page.getByTestId('proxy-preset-item-burp')).toContainText(
        'http://127.0.0.1:8081'
      );

      await page.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-presets-editor-form')).toHaveCount(0);

      for (const p of [page, page2]) {
        await expect(p.getByTestId('proxy-preset-item-burp')).toContainText('Burp Lab');
        await expect(p.getByTestId('proxy-preset-item-burp')).toContainText(
          'http://127.0.0.1:8081'
        );
      }

      // 2. Partial conflict: Window 2 edits name + URL, Window 1 edits URL only -> conflict banner + auto-merged name + overwrite
      await page.getByTestId('proxy-preset-edit-proxyman').click();
      await page2.getByTestId('proxy-preset-edit-proxyman').click();

      await page2.getByTestId('proxy-presets-input-name').fill('Proxyman Remote');
      await page2.getByTestId('proxy-presets-input-url').fill('http://127.0.0.1:9092');
      await page2.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-preset-item-proxyman')).toContainText(
        'http://127.0.0.1:9092'
      );

      await page.getByTestId('proxy-presets-input-url').fill('http://127.0.0.1:9091');
      await page.getByTestId('proxy-presets-save-btn').click();

      await expect(page.getByTestId('proxy-presets-conflict-banner')).toBeVisible();
      await expect(page.getByTestId('proxy-presets-conflict-banner')).toContainText(
        'http://127.0.0.1:9092'
      );
      await expect(page.getByTestId('proxy-presets-input-name')).toHaveValue('Proxyman Remote');
      await expect(page.getByTestId('proxy-presets-input-url')).toHaveValue(
        'http://127.0.0.1:9091'
      );
      await expect(page2.getByTestId('proxy-preset-item-proxyman')).toContainText(
        'http://127.0.0.1:9092'
      );

      // Confirm overwrite keeps remote non-conflicting name and saves local URL
      await page.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-presets-editor-form')).toHaveCount(0);
      for (const p of [page, page2]) {
        await expect(p.getByTestId('proxy-preset-item-proxyman')).toContainText('Proxyman Remote');
        await expect(p.getByTestId('proxy-preset-item-proxyman')).toContainText(
          'http://127.0.0.1:9091'
        );
      }

      // 3. Same-field conflict resolved via "Load Latest"
      await page.getByTestId('proxy-preset-edit-charles').click();
      await page2.getByTestId('proxy-preset-edit-charles').click();

      await page2.getByTestId('proxy-presets-input-name').fill('Charles Latest');
      await page2.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-preset-item-charles')).toContainText('Charles Latest');

      await page.getByTestId('proxy-presets-input-name').fill('Charles Stale');
      await page.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-presets-conflict-banner')).toBeVisible();

      await page.getByTestId('proxy-presets-conflict-reload-btn').click();
      await expect(page.getByTestId('proxy-presets-conflict-banner')).toHaveCount(0);
      await expect(page.getByTestId('proxy-presets-input-name')).toHaveValue('Charles Latest');
    } finally {
      await page2.close();
    }

    expect(consoleErrors).toEqual([]);
  });

  test('preserves draft and shows an error when localStorage quota is exhausted while saving proxy presets', async ({
    context,
    page,
  }) => {
    const consoleErrors: string[] = [];
    const attachErrorListeners = (p: typeof page) => {
      p.on('pageerror', (e) => consoleErrors.push(e.message));
      p.on('console', (m) => {
        if (m.type() === 'error') consoleErrors.push(m.text());
      });
    };

    const page2 = await context.newPage();
    attachErrorListeners(page);
    attachErrorListeners(page2);

    try {
      const targetUrl = `${server.baseURL}/?tab=settings&settingsTab=proxy_presets`;
      await page.setViewportSize({ width: 1280, height: 800 });
      await page2.setViewportSize({ width: 1280, height: 800 });
      await Promise.all([page.goto(targetUrl), page2.goto(targetUrl)]);
      await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
      await expect(page2.getByTestId('settings-pane-proxy_presets')).toBeVisible();

      // Exhaust real browser localStorage quota
      await page.evaluate(() => {
        const fill = (prefix: string, size: number) => {
          const chunk = 'x'.repeat(size);
          let idx = 0;
          while (true) {
            try {
              localStorage.setItem(`${prefix}-${idx}`, chunk);
              idx += 1;
            } catch {
              break;
            }
          }
        };
        fill('quota-fill-mb', 512 * 1024);
        fill('quota-fill-kb', 16 * 1024);
        fill('quota-fill-sm', 512);
        fill('quota-fill-xs', 32);
      });

      // Attempt to add a new preset while storage is full
      await page.getByTestId('proxy-presets-add-btn').click();
      await page.getByTestId('proxy-presets-input-name').fill('Quota Lab');
      await page.getByTestId('proxy-presets-input-url').fill('socks5h://10.20.0.5:1080');
      await page.getByTestId('proxy-presets-save-btn').click();

      // Editor stays open with unsaved values preserved, error alert shown, and list untouched
      await expect(page.getByTestId('proxy-presets-editor-form')).toBeVisible();
      await expect(page.getByTestId('proxy-presets-save-error')).toBeVisible();
      await expect(page.getByTestId('proxy-presets-input-name')).toHaveValue('Quota Lab');
      await expect(page.getByTestId('proxy-presets-input-url')).toHaveValue(
        'socks5h://10.20.0.5:1080'
      );
      await expect(page.getByTestId('settings-pane-proxy_presets')).not.toContainText(
        'socks5h://10.20.0.5:1080'
      );
      await expect(page2.getByTestId('settings-pane-proxy_presets')).not.toContainText('Quota Lab');

      // Free storage space and retry saving without re-entering the form
      await page.evaluate(() => {
        for (let i = localStorage.length - 1; i >= 0; i--) {
          const key = localStorage.key(i);
          if (key && key.startsWith('quota-fill-')) {
            localStorage.removeItem(key);
          }
        }
      });

      await page.getByTestId('proxy-presets-save-btn').click();
      await expect(page.getByTestId('proxy-presets-editor-form')).toHaveCount(0);
      await expect(page.getByTestId('settings-pane-proxy_presets')).toContainText('Quota Lab');
      await expect(page.getByTestId('settings-pane-proxy_presets')).toContainText(
        'socks5h://10.20.0.5:1080'
      );
      await expect(page2.getByTestId('settings-pane-proxy_presets')).toContainText('Quota Lab');
    } finally {
      await page2.close();
    }

    expect(consoleErrors).toEqual([]);
  });

  test('re-opens proxy presets when the same cross-window navigation message arrives after switching settings tabs manually', async ({
    context,
    page,
  }) => {
    const consoleErrors: string[] = [];
    const attachErrorListeners = (p: typeof page) => {
      p.on('pageerror', (e) => consoleErrors.push(e.message));
      p.on('console', (m) => {
        if (m.type() === 'error') consoleErrors.push(m.text());
      });
    };

    const page2 = await context.newPage();
    attachErrorListeners(page);
    attachErrorListeners(page2);

    const postNavigateProxyPresets = async () => {
      await page2.evaluate(() => {
        const ch = new BroadcastChannel('noone-control-sync');
        const message = {
          type: 'navigate-control-hub',
          tab: 'settings',
          settingsTab: 'proxy_presets',
        };
        // BroadcastChannel.postMessage accepts a single message argument (unlike Window.postMessage).
        // oxlint-disable-next-line unicorn/require-post-message-target-origin
        ch.postMessage(message);
        ch.close();
      });
    };

    try {
      await page.setViewportSize({ width: 1280, height: 800 });
      await page2.setViewportSize({ width: 1280, height: 800 });
      await Promise.all([page.goto(server.baseURL), page2.goto(server.baseURL)]);
      await expect(page.getByTestId('home-view')).toBeVisible();
      await expect(page2.getByTestId('home-view')).toBeVisible();

      // First cross-window navigation to proxy presets
      await postNavigateProxyPresets();
      await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();

      // User manually switches to Appearance inside Settings
      await page.getByTestId('settings-tab-appearance').click();
      await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
      await expect(page.getByTestId('settings-pane-proxy_presets')).toHaveCount(0);

      // Second identical cross-window navigation must switch back to proxy presets
      await postNavigateProxyPresets();
      await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();

      // Switch to Appearance, leave Settings to Home, then trigger the same navigation again
      await page.getByTestId('settings-tab-appearance').click();
      await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
      await page.getByTestId('nav-home').click();
      await expect(page.getByTestId('home-view')).toBeVisible();

      await postNavigateProxyPresets();
      await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
    } finally {
      await page2.close();
    }

    expect(consoleErrors).toEqual([]);
  });

  test('Appearance language defaults to system and resolves from browser locale with override persistence', async ({
    browser,
  }) => {
    const zhContext = await browser.newContext({
      locale: 'zh-CN',
      viewport: { width: 1280, height: 800 },
    });
    try {
      const page = await zhContext.newPage();
      await page.goto(`${server.baseURL}/?tab=settings`);
      await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute(
        'data-locale-mode',
        'system'
      );
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');
      await expect(page.getByTestId('hub-page-title')).toHaveText('设置');
      await expect(page.getByTestId('locale-option-system')).toContainText('跟随系统');

      // Explicit override to English persists across reload
      await page.getByTestId('locale-option-en').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      await expect(page.getByTestId('hub-page-title')).toHaveText('Settings');
      await page.reload();
      await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale-mode', 'en');
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'en');
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');

      // Switching back to System restores zh-CN and persists across reload
      await page.getByTestId('locale-option-system').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute(
        'data-locale-mode',
        'system'
      );
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');
      await expect(page.getByTestId('hub-page-title')).toHaveText('设置');
      await page.reload();
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute(
        'data-locale-mode',
        'system'
      );
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
    } finally {
      await zhContext.close();
    }

    const frContext = await browser.newContext({
      locale: 'fr-FR',
      viewport: { width: 1280, height: 800 },
    });
    try {
      const page = await frContext.newPage();
      await page.goto(`${server.baseURL}/?tab=settings`);
      await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute(
        'data-locale-mode',
        'system'
      );
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'en');
      await expect(page.getByTestId('hub-page-title')).toHaveText('Settings');
    } finally {
      await frContext.close();
    }
  });

  test('reports corrupted proxy presets storage without silently restoring defaults until explicit reset', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=proxy_presets`);
    await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();

    const corruptedRaw = '{corrupted-proxy-presets';
    await page.evaluate((raw) => {
      localStorage.setItem('noone-proxy-presets', raw);
    }, corruptedRaw);
    await page.reload();

    await expect(page.getByTestId('settings-pane-proxy_presets')).toBeVisible();
    await expect(page.getByTestId('proxy-presets-corrupt-banner')).toBeVisible();
    await expect(page.getByTestId('proxy-preset-item-burp')).toHaveCount(0);

    // Attempting to save while storage is corrupted refuses overwrite, keeps draft open, and preserves raw storage.
    await page.getByTestId('proxy-presets-add-btn').click();
    await page.getByTestId('proxy-presets-input-name').fill('Blocked Save');
    await page.getByTestId('proxy-presets-input-url').fill('http://127.0.0.1:8123');
    await page.getByTestId('proxy-presets-save-btn').click();
    await expect(page.getByTestId('proxy-presets-save-error')).toBeVisible();
    await expect(page.getByTestId('proxy-presets-input-name')).toHaveValue('Blocked Save');
    const stillCorrupted = await page.evaluate(() => localStorage.getItem('noone-proxy-presets'));
    expect(stillCorrupted).toBe(corruptedRaw);

    // Explicit reset restores defaults and clears the warning banner.
    await page.getByTestId('proxy-presets-corrupt-reset-btn').click();
    await expect(page.getByTestId('proxy-presets-corrupt-banner')).toHaveCount(0);
    await expect(page.getByTestId('proxy-preset-item-burp')).toBeVisible();

    expect(consoleErrors).toEqual([]);
  });
});

test.describe('Settings Updates & Workspace Java Runtime E2E', () => {
  test('validates Workspace Java Runtime config and checks About Software Updates against local feed', async ({
    page,
  }) => {
    const unexpectedConsoleErrors = attachConsoleErrorCollector(page, {
      ignore: (text) => text.includes('the server responded with a status of 400 (Bad Request)'),
    });

    const { publicKey, privateKey } = crypto.generateKeyPairSync('ed25519');
    const pubJwk = publicKey.export({ format: 'jwk' });
    const testPubKeyBase64 = Buffer.from(pubJwk.x!, 'base64url').toString('base64');

    const goArch = process.arch === 'arm64' ? 'arm64' : 'amd64';
    const sumsContent =
      [
        `${'a'.repeat(64)}  noone-2099.12.0-rc.1-${goArch}.dmg`,
        `${'b'.repeat(64)}  noone-2099.12.0-rc.1-${goArch}-no-jre.dmg`,
        `${'c'.repeat(64)}  noone-2099.12.0-rc.1-windows-${goArch}.zip`,
        `${'d'.repeat(64)}  noone-2099.12.0-rc.1-windows-${goArch}-no-jre.zip`,
        `${'e'.repeat(64)}  noone-2099.12.0-rc.1-linux-${goArch}.tar.gz`,
        `${'f'.repeat(64)}  noone-2099.12.0-rc.1-linux-${goArch}-no-jre.tar.gz`,
      ].join('\n') + '\n';
    const sumsSig =
      crypto
        .sign(null, Buffer.from(`noone release 2099.12.0-rc.1\n${sumsContent}`, 'utf8'), privateKey)
        .toString('base64') + '\n';

    const feedServer = http.createServer((req, res) => {
      if (req.url === '/channels/preview.json') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            channel: 'preview',
            version: '2099.12.0-rc.1',
            tag: 'v2099.12.0-rc.1',
            prerelease: true,
            published_at: '2026-12-23T00:00:00Z',
            url: 'https://github.com/ReaJason/No-One/releases/tag/v2099.12.0-rc.1',
          })
        );
        return;
      }
      if (req.url === '/channels/stable.json') {
        res.writeHead(404);
        res.end('not found');
        return;
      }
      if (req.url === '/releases/v2099.12.0-rc.1.json') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(
          JSON.stringify({
            tag_name: 'v2099.12.0-rc.1',
            prerelease: true,
            html_url: 'https://github.com/ReaJason/No-One/releases/tag/v2099.12.0-rc.1',
            body: [
              '## Features',
              '',
              '- Add **rendered update popover** with `Ed25519` verification ([#99](https://github.com/ReaJason/No-One/pull/99))',
              '',
              '### Install',
              '',
              'Standard packages bundle a minimal JRE; `-no-jre` variants use a local JDK 8+. An installed NoOne updates itself.',
              '',
              '- **macOS (Apple Silicon):** `noone-2099.12.0-rc.1-arm64.dmg` (no JRE: `noone-2099.12.0-rc.1-arm64-no-jre.dmg`)',
              '',
              'If macOS blocks first launch, run `xattr -cr /Applications/NoOne.app` after dragging `NoOne.app` to `/Applications`.',
              '',
              '<!-- lang:zh -->',
              '',
              '## 新功能',
              '',
              '- 新增带 `Ed25519` 校验的**渲染更新弹窗** ([#99](https://github.com/ReaJason/No-One/pull/99))',
              '',
              '### 安装',
              '',
              '已安装的 NoOne 支持应用内自动更新。',
            ].join('\n'),
          })
        );
        return;
      }
      if (req.url === '/download/v2099.12.0-rc.1/SHA256SUMS.txt') {
        res.writeHead(200, { 'Content-Type': 'text/plain' });
        res.end(sumsContent);
        return;
      }
      if (req.url === '/download/v2099.12.0-rc.1/SHA256SUMS.txt.sig') {
        res.writeHead(200, { 'Content-Type': 'text/plain' });
        res.end(sumsSig);
        return;
      }
      res.writeHead(404);
      res.end('not found');
    });

    await new Promise<void>((resolve) => feedServer.listen(0, '127.0.0.1', resolve));
    const addr = feedServer.address();
    if (!addr || typeof addr === 'string') {
      throw new Error('failed to bind local update feed server');
    }
    const feedURL = `http://127.0.0.1:${addr.port}`;

    const customServer = await startHeadlessServer('noone-updates-e2e-', {
      env: { NOONE_UPDATE_FEED: feedURL, NOONE_UPDATE_PUBLIC_KEY: testPubKeyBase64 },
    });

    try {
      await page.setViewportSize({ width: 1280, height: 800 });
      await page.goto(`${customServer.baseURL}/?tab=settings&settingsTab=workspace`);
      await expect(page.getByTestId('settings-javagen-section')).toBeVisible();

      // Invalid custom Java path shows inline error without crashing.
      await page.getByTestId('settings-javagen-path-input').fill('/nonexistent/noone/jdk-path');
      await page.getByTestId('settings-javagen-save-btn').click();
      await expect(page.getByTestId('settings-javagen-error')).toBeVisible();

      // Auto-detect reset clears the invalid path and error.
      await page.getByTestId('settings-javagen-reset-btn').click();
      await expect(page.getByTestId('settings-javagen-error')).toHaveCount(0);
      await expect(page.getByTestId('settings-javagen-path-input')).toHaveValue('');

      // Switch to About tab, wait for initial status load, and verify dynamic version + Software Updates flow.
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes('/api/updates/status') &&
            res.request().method() === 'GET' &&
            res.ok()
        ),
        page.getByTestId('settings-tab-about').click(),
      ]);
      await expect(page.getByTestId('settings-updates-section')).toBeVisible();
      await expect(page.getByTestId('about-version-value')).not.toBeEmpty();
      await expect(page.getByTestId('settings-about-meta')).not.toContainText('Version');

      // Update proxy controls are removed; auto-check defaults to On and persists Off/On toggles.
      await expect(page.getByTestId('settings-updates-proxy-input')).toHaveCount(0);
      await expect(page.getByTestId('settings-updates-proxy-toggle')).toHaveCount(0);
      await expect(page.getByTestId('settings-updates-autocheck')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes('/api/updates/settings') &&
            res.request().method() === 'PUT' &&
            res.ok()
        ),
        page.getByTestId('settings-updates-autocheck').click(),
      ]);
      await expect(page.getByTestId('settings-updates-autocheck')).toHaveAttribute(
        'aria-checked',
        'false'
      );
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes('/api/updates/settings') &&
            res.request().method() === 'PUT' &&
            res.ok()
        ),
        page.getByTestId('settings-updates-autocheck').click(),
      ]);
      await expect(page.getByTestId('settings-updates-autocheck')).toHaveAttribute(
        'aria-checked',
        'true'
      );

      // Ensure stable channel reports no release, then switch to preview channel and verify v2099.12.0-rc.1.
      const stableItem = page.getByTestId('settings-updates-channel-stable');
      if (
        (await stableItem.getAttribute('aria-checked')) !== 'true' &&
        (await stableItem.getAttribute('data-checked')) === null
      ) {
        await Promise.all([
          page.waitForResponse(
            (res) =>
              res.url().includes('/api/updates/settings') &&
              res.request().method() === 'PUT' &&
              res.ok()
          ),
          stableItem.click(),
        ]);
      }
      await expect(stableItem).toHaveAttribute('aria-checked', 'true');
      await page.getByTestId('settings-updates-check-btn').click();
      await expect(page.getByTestId('settings-updates-result')).toContainText(
        'No published release'
      );
      await expect(page.getByTestId('settings-updates-live-status')).toHaveCount(0);

      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes('/api/updates/settings') &&
            res.request().method() === 'PUT' &&
            res.ok()
        ),
        page.getByTestId('settings-updates-channel-preview').click(),
      ]);
      await page.getByTestId('settings-updates-check-btn').click();
      await expect(page.getByTestId('settings-updates-result')).toBeVisible();
      await expect(page.getByTestId('settings-updates-result')).toContainText('v2099.12.0-rc.1');
      await expect(page.getByTestId('settings-updates-result')).not.toContainText('Install');
      await expect(page.getByTestId('settings-updates-result')).not.toContainText('xattr -cr');
      await expect(page.getByTestId('settings-updates-release-link')).toHaveCount(0);

      // Header update button appears with target version + current version and rendered Markdown changelog.
      const headerUpdateBtn = page.getByTestId('header-update-btn');
      await expect(headerUpdateBtn).toBeVisible();
      await expect(headerUpdateBtn).toContainText('v2099.12.0-rc.1');
      await headerUpdateBtn.click();
      await expect(page.getByTestId('header-update-popover')).toBeVisible();
      await expect(page.getByTestId('header-update-title')).toContainText('v2099.12.0-rc.1');
      await expect(page.getByTestId('header-update-current-version')).not.toBeEmpty();
      await expect(page.getByTestId('header-update-release-link')).toHaveAttribute(
        'href',
        'https://github.com/ReaJason/No-One/releases/tag/v2099.12.0-rc.1'
      );
      const headerNotes = page.getByTestId('header-update-notes');
      await expect(headerNotes).toContainText('rendered update popover');
      await expect(headerNotes).not.toContainText('Install');
      await expect(headerNotes).not.toContainText('渲染更新弹窗');
      await expect(headerNotes.locator('strong')).toContainText('rendered update popover');
      await expect(headerNotes.locator('code')).toContainText('Ed25519');
      await expect(headerNotes.locator('a')).toHaveAttribute(
        'href',
        'https://github.com/ReaJason/No-One/pull/99'
      );

      // Switching UI locale to Chinese renders the <!-- lang:zh --> section without Install boilerplate.
      await page.getByTestId('header-update-later-btn').click();
      await expect(page.getByTestId('header-update-popover')).toHaveCount(0);
      await page.getByTestId('settings-tab-appearance').click();
      await page.getByTestId('locale-option-zh').click();
      await expect(page.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');
      await headerUpdateBtn.click();
      await expect(headerNotes).toContainText('渲染更新弹窗');
      await expect(headerNotes).not.toContainText('rendered update popover');
      await expect(headerNotes).not.toContainText('安装');
      await page.getByTestId('header-update-later-btn').click();
      await page.getByTestId('locale-option-system').click();

      // Switching back from preview to stable immediately clears stale preview results and header pill.
      await page.getByTestId('settings-tab-about').click();
      await Promise.all([
        page.waitForResponse(
          (res) =>
            res.url().includes('/api/updates/settings') &&
            res.request().method() === 'PUT' &&
            res.ok()
        ),
        page.getByTestId('settings-updates-channel-stable').click(),
      ]);
      await expect(page.getByTestId('settings-updates-result')).toHaveCount(0);
      await expect(page.getByTestId('header-update-btn')).toHaveCount(0);

      expect(unexpectedConsoleErrors).toEqual([]);
    } finally {
      await customServer.stop();
      await new Promise<void>((resolve) => feedServer.close(() => resolve()));
    }
  });
});
