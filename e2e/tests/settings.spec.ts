import { expect, test } from '@playwright/test';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';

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
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Header no longer displays GitHub, locale switcher, or theme switcher
    await expect(page.getByTestId('github-link')).toHaveCount(0);
    await expect(page.getByTestId('locale-switcher')).toHaveCount(0);
    await expect(page.getByTestId('theme-switcher')).toHaveCount(0);

    // Verify Settings navigation button lives inside SidebarFooter
    const footerSettings = page.locator('[data-slot="sidebar-footer"] [data-testid="nav-settings"]');
    await expect(footerSettings).toBeVisible();

    // Open Settings via top-right Settings button
    const headerSettingsBtn = page.getByTestId('header-settings-btn');
    await expect(headerSettingsBtn).toBeVisible();
    await headerSettingsBtn.click();
    await expect(page.getByTestId('settings-view')).toBeVisible();
    await expect(headerSettingsBtn).toHaveAttribute('aria-pressed', 'true');
    await expect(footerSettings).toHaveAttribute('aria-current', 'page');
    await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();

    // Verify Kiri-style two-column layout: every pane sits to the right of the left tab rail
    const tabsBox = (await page.getByTestId('settings-tabs').boundingBox())!;
    const tabIds = ['appearance', 'transfers', 'process_tags', 'portscan', 'workspace', 'about'] as const;
    for (const id of tabIds) {
      const tabBtn = page.getByTestId(`settings-tab-${id}`);
      await tabBtn.click();
      await expect(tabBtn).toHaveAttribute('aria-current', 'true');
      const pane = page.getByTestId(`settings-pane-${id}`);
      await expect(pane).toBeVisible();
      const paneBox = (await pane.boundingBox())!;
      expect(paneBox.x).toBeGreaterThanOrEqual(tabsBox.x + tabsBox.width);
    }

    // Verify About contains GitHub link pointing to ReaJason/No-One
    const githubLink = page.getByTestId('github-link');
    await expect(githubLink).toBeVisible();
    await expect(githubLink).toHaveAttribute('href', 'https://github.com/ReaJason/No-One');

    // Switch back to Appearance and verify Language + Theme + Preview Cards
    await page.getByTestId('settings-tab-appearance').click();
    await expect(page.getByTestId('locale-switcher')).toBeVisible();
    await expect(page.getByTestId('theme-switcher')).toBeVisible();

    // Switch language to Chinese and verify UI updates
    await page.getByTestId('locale-option-zh').click();
    await expect(page.getByTestId('hub-page-title')).toHaveText('设置');
    await expect(page.getByTestId('settings-tab-appearance')).toContainText('外观');
    await expect(page.getByTestId('settings-tab-about')).toContainText('关于');

    // Switch back to English
    await page.getByTestId('locale-option-en').click();
    await expect(page.getByTestId('hub-page-title')).toHaveText('Settings');

    // Switch theme via segmented control & preview cards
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

    // Verify Accent presets + custom color palette popover and arbitrary hex input
    await page.getByTestId('accent-option-purple').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'purple');
    await expect(page.getByTestId('accent-option-purple')).toHaveAttribute('aria-checked', 'true');

    await page.getByTestId('accent-option-custom').click();
    await expect(page.getByTestId('accent-color-popover')).toBeVisible();
    const firstPaletteDot = page
      .getByTestId('accent-color-popover')
      .locator('[data-testid^="accent-palette-"]')
      .first();
    await firstPaletteDot.click();
    await expect(page.getByTestId('accent-color-popover')).toHaveCount(0);
    await expect(page.getByTestId('accent-option-custom')).toHaveAttribute('aria-checked', 'true');

    await page.getByTestId('accent-option-custom').click();
    await page.getByTestId('accent-custom-hex-input').fill('#e11d48');
    await page.getByTestId('accent-custom-apply-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', '#e11d48');
    await expect(page.getByTestId('accent-option-custom')).toHaveAttribute('aria-checked', 'true');

    await page.getByTestId('appearance-interface-font').selectOption('Inter');
    await page.getByTestId('appearance-mono-font').selectOption('JetBrains Mono');

    // Measure icon visual size before and after switching Magpie-style discrete Text size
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
    expect(domAppearance.uiFont).toContain('Inter');
    expect(domAppearance.monoFont).toContain('JetBrains Mono');
    expect(domAppearance.cssZoom).toBe('1.25');
    expect(domAppearance.logFontSize).toBe('15px');

    // Verify left tab rail stays static while the right Settings pane body scrolls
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

    // Verify Reset Appearance restores all defaults
    await page.getByTestId('appearance-reset-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-accent', 'blue');
    await expect(page.getByTestId('appearance-text-size')).toHaveAttribute('data-text-size', '100');
    await expect(page.getByTestId('appearance-log-font-size-value')).toHaveText('11px');

    // Verify Transfers settings persist and reset cleanly
    await page.getByTestId('settings-tab-transfers').click();
    await page.getByTestId('settings-xfer-chunk-preset-512').click();
    await expect(page.getByTestId('settings-xfer-chunk-input')).toHaveValue('512');
    await page.getByTestId('settings-xfer-checksum-md5').click();
    const stored = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('noone-file-transfer-settings') || '{}')
    );
    expect(stored.chunkSizeKiB).toBe(512);
    expect(stored.checksumAlgorithm).toBe('md5');

    await page.getByTestId('settings-xfer-reset-btn').click();
    await expect(page.getByTestId('settings-xfer-chunk-input')).toHaveValue('256');

    // Verify Risk Port presets tab: create custom preset, edit built-in preset, persist across reload, delete custom, and reset defaults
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

    // Edit built-in Database & Cache preset
    await page.getByTestId('settings-portscan-edit-database').click();
    await expect(page.getByTestId('portscan-preset-dialog')).toBeVisible();
    await page.getByTestId('portscan-preset-name-input').fill('Core DBs');
    await page.getByTestId('portscan-preset-ports-input').fill('3306, 6379, 6380');
    await page.getByTestId('portscan-preset-save-btn').click();
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('Core DBs');
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('6380');

    // Reload directly into Settings -> Risk Ports via deep-link and confirm SQLite persistence
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=portscan`);
    await expect(page.getByTestId('settings-pane-portscan')).toBeVisible();
    await expect(page.getByTestId('settings-portscan-list')).toContainText('Custom Ops');
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('Core DBs');

    // Reset built-in defaults (restores database preset while keeping Custom Ops)
    await page.getByTestId('settings-portscan-reset-btn').click();
    await page.getByTestId('portscan-preset-reset-confirm-btn').click();
    await expect(page.getByTestId('settings-portscan-preset-database')).toContainText('Database & Cache');
    await expect(page.getByTestId('settings-portscan-list')).toContainText('Custom Ops');

    // Delete Custom Ops preset
    const customDeleteBtn = page
      .locator('[data-testid^="settings-portscan-delete-preset_"]')
      .first();
    await customDeleteBtn.click();
    await page.getByTestId('portscan-preset-delete-confirm-btn').click();
    await expect(page.getByTestId('settings-portscan-list')).not.toContainText('Custom Ops');

    // Verify Workspace tab shows directory paths and navigates to MCP
    await page.getByTestId('settings-tab-workspace').click();
    await expect(page.getByTestId('settings-ws-dir')).toContainText(server.workspaceDir);
    await page.getByTestId('settings-open-mcp-btn').click();
    await expect(page.getByTestId('mcp-view')).toBeVisible();

    expect(consoleErrors).toEqual([]);
  });
});
