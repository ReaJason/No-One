import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';

const GUARDED_AXE_RULES = [
  'button-name',
  'aria-allowed-attr',
  'aria-required-children',
  'aria-required-parent',
  'aria-roles',
  'aria-valid-attr',
  'aria-valid-attr-value',
  'nested-interactive',
];

async function expectNoAriaViolations(page: Page, contextLabel: string): Promise<void> {
  const results = await new AxeBuilder({ page }).withRules(GUARDED_AXE_RULES).analyze();
  const severe = results.violations.filter(
    (v) =>
      v.impact === 'critical' ||
      v.impact === 'serious' ||
      GUARDED_AXE_RULES.includes(v.id)
  );
  expect(
    severe.map((v) => ({
      id: v.id,
      impact: v.impact,
      help: v.help,
      nodes: v.nodes.map((n) => n.html),
    })),
    `Expected zero ARIA / button-name / nested-interactive violations in ${contextLabel}`
  ).toEqual([]);
}

test.describe('Accessibility (WCAG 2.2 ARIA Primitives & Axe Regression)', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-a11y-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('all hub views pass axe ARIA checks in light and dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    const hubViews: Array<{ navTestId: string; viewTestId: string; name: string }> = [
      { navTestId: 'nav-home', viewTestId: 'home-view', name: 'home' },
      { navTestId: 'nav-generator', viewTestId: 'generator-view', name: 'generator' },
      {
        navTestId: 'nav-traffic-profiles',
        viewTestId: 'traffic-profiles-view',
        name: 'traffic-profiles',
      },
      {
        navTestId: 'nav-tunnel-proxies',
        viewTestId: 'tunnel-proxies-view',
        name: 'tunnel-proxies',
      },
      { navTestId: 'nav-mcp', viewTestId: 'mcp-view', name: 'mcp' },
      { navTestId: 'nav-local', viewTestId: 'local-data-view', name: 'local' },
      { navTestId: 'nav-settings', viewTestId: 'settings-view', name: 'settings' },
    ];

    for (const theme of ['light', 'dark'] as const) {
      await page.getByTestId('nav-settings').click();
      await expect(page.getByTestId('settings-view')).toBeVisible();
      await page.getByTestId(`theme-option-${theme}`).click();
      if (theme === 'dark') {
        await expect(page.locator('html')).toHaveClass(/dark/);
      } else {
        await expect(page.locator('html')).not.toHaveClass(/dark/);
      }

      for (const view of hubViews) {
        await page.getByTestId(view.navTestId).click();
        await expect(page.getByTestId(view.viewTestId)).toBeVisible();
        await expectNoAriaViolations(page, `${view.name}:${theme}`);
      }
    }
  });

  test('Local Data combobox trigger and clear controls expose localized aria-labels', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-local').click();
    await expect(page.getByTestId('local-data-view')).toBeVisible();

    const trigger = page.locator('button[aria-label="Toggle options"]').first();
    await expect(trigger).toBeVisible();
    await expect(trigger).toHaveAttribute('aria-label', 'Toggle options');
    await expectNoAriaViolations(page, 'local-data:combobox-closed');

    // Open combobox and select the first option so ComboboxClear renders
    await trigger.click();
    const firstOption = page.locator('[data-slot="combobox-item"]').first();
    if ((await firstOption.count()) > 0) {
      await firstOption.click();
      const clearBtn = page.locator('button[aria-label="Clear selection"]').first();
      if ((await clearBtn.count()) > 0) {
        await expect(clearBtn).toHaveAttribute('aria-label', 'Clear selection');
      }
    }
    await expectNoAriaViolations(page, 'local-data:combobox-active');
  });

  test('Settings custom accent picker is decoupled from role=radio and supports keyboard navigation', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-settings').click();
    await expect(page.getByTestId('settings-view')).toBeVisible();

    const accentGroup = page.getByTestId('appearance-accent-group');
    const customBtn = page.getByTestId('accent-option-custom');
    await expect(accentGroup).toHaveAttribute('role', 'radiogroup');
    await expect(accentGroup.locator('[data-testid="accent-option-custom"]')).toHaveCount(0);
    await expect(customBtn).not.toHaveAttribute('role', 'radio');
    await expect(customBtn).toHaveAttribute('aria-pressed', 'false');
    await expect(customBtn).toHaveAttribute('aria-expanded', 'false');

    // Keyboard navigation moves from the last preset radio to the sibling custom button and back
    const lastPreset = accentGroup.locator('button[role="radio"]').last();
    await lastPreset.focus();
    await page.keyboard.press('ArrowRight');
    await expect(customBtn).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(lastPreset).toBeFocused();

    // Open custom color popover and audit
    await customBtn.click();
    await expect(page.getByTestId('accent-color-popover')).toBeVisible();
    await expect(customBtn).toHaveAttribute('aria-expanded', 'true');
    await expectNoAriaViolations(page, 'settings:custom-accent-popover');

    await page.getByTestId('accent-custom-hex-input').fill('#2563eb');
    await page.getByTestId('accent-custom-apply-btn').click();
    await expect(page.getByTestId('accent-color-popover')).toHaveCount(0);
    await expect(customBtn).toHaveAttribute('aria-pressed', 'true');
    await expectNoAriaViolations(page, 'settings:custom-accent-selected');
  });

  test('QuickSwitcher uses semantic role=group rows without nested buttons in role=option', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Seed a site via the Create Site modal so site rows with sibling subtool buttons render in QuickSwitcher
    const createBtn = page
      .getByTestId('open-create-site-btn')
      .or(page.getByTestId('onboarding-create-site-btn'));
    await createBtn.first().click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('A11y Demo Site');
    await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/demo.php');
    const createRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createRespPromise;
    expect(createResp.ok()).toBeTruthy();
    await expect(page.getByTestId('create-site-modal')).toBeHidden();

    await page.getByTestId('quick-switcher-trigger').click();
    const modal = page.getByTestId('quick-switcher-modal');
    await expect(modal).toBeVisible();

    // Zero invalid listbox/option containers or nested buttons
    await expect(modal.locator('[role="listbox"]')).toHaveCount(0);
    await expect(modal.locator('[role="option"]')).toHaveCount(0);
    await expect(modal.locator('button button')).toHaveCount(0);
    await expect(modal.locator('[role="group"]').first()).toBeVisible();
    await expectNoAriaViolations(page, 'quick-switcher:open');

    // Keyboard navigation and search filtering remain functional
    const input = page.getByTestId('quick-switcher-input');
    await input.fill('MCP');
    await expect(page.locator('#quick-switcher-option-nav\\:mcp')).toHaveAttribute(
      'data-quick-active',
      'true'
    );
    await input.press('Enter');
    await expect(modal).toHaveCount(0);
    await expect(page.getByTestId('mcp-view')).toBeVisible();
  });

  test('Generator history rows have zero nested interactive controls and pass axe', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-generator').click();
    await expect(page.getByTestId('generator-view')).toBeVisible();

    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('create-site-copy-script')).toBeVisible();

    await page.getByTestId('generator-history-toggle-btn').click();
    const historyPanel = page.getByTestId('generator-history-panel');
    await expect(historyPanel).toBeVisible();

    // Verify primary history item is a native button with no nested buttons inside
    const firstHistoryItem = historyPanel
      .locator('[data-testid^="generator-history-item-"]')
      .first();
    await expect(firstHistoryItem).toBeVisible();
    const tagName = await firstHistoryItem.evaluate((el) => el.tagName.toLowerCase());
    expect(tagName).toBe('button');
    await expect(historyPanel.locator('[role="button"] button')).toHaveCount(0);
    await expect(historyPanel.locator('button button')).toHaveCount(0);
    await expectNoAriaViolations(page, 'generator:history-open');
  });

  test('MCP disclosure toggles expose accurate aria-expanded and aria-controls states', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-mcp').click();
    await expect(page.getByTestId('mcp-view')).toBeVisible();

    const templateBtn = page.getByTestId('mcp-template-toggle-btn');
    await expect(templateBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(templateBtn).toHaveAttribute('aria-controls', 'mcp-client-template-panel');
    await templateBtn.click();
    await expect(templateBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#mcp-client-template-panel')).toBeVisible();

    const toolsBtn = page.getByTestId('mcp-tools-catalog-toggle');
    await expect(toolsBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(toolsBtn).toHaveAttribute('aria-controls', 'mcp-tools-catalog');
    await toolsBtn.click();
    await expect(toolsBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#mcp-tools-catalog')).toBeVisible();

    await expectNoAriaViolations(page, 'mcp:disclosures-expanded');
  });
});
