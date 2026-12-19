import { expect, test } from '@playwright/test';

import {
  flushBrowserTasks,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';

test.describe('Hover Overlay Timing, Group Swap, Keyboard & Touch E2E', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-hover-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('toolbar labels enforce 500ms delay, swap in place across gaps, reset after 400ms, and dismiss on press', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.clock.install();
    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();
    // Use the browser clock and leave margin for the protocol round trip before pausing timers.
    const pauseAt = await page.evaluate(() => Date.now() + 1_000);
    await page.clock.pauseAt(pauseAt);

    const bellBtn = page.getByTestId('notification-bell-btn');
    const settingsBtn = page.getByTestId('header-settings-btn');
    const tooltip = page.getByRole('tooltip');
    const tooltipContent = page.locator('[data-slot="tooltip-content"]');

    const bellBox = (await bellBtn.boundingBox())!;
    const settingsBox = (await settingsBtn.boundingBox())!;

    const center = (b: { x: number; y: number; width: number; height: number }) => ({
      x: b.x + b.width / 2,
      y: b.y + b.height / 2,
    });

    // 1. Fast sweep across the toolbar opens no labels.
    await page.mouse.move(center(bellBox).x, center(bellBox).y);
    await page.clock.runFor(80);
    await page.mouse.move(center(settingsBox).x, center(settingsBox).y);
    await page.clock.runFor(80);
    await page.mouse.move(20, 200);
    await page.clock.runFor(120);
    await expect(tooltip).toHaveCount(0);

    // 2. Resting on one button opens after 500ms (not yet open at 260ms).
    await page.mouse.move(center(bellBox).x, center(bellBox).y);
    await page.clock.runFor(260);
    await expect(tooltip).toHaveCount(0);

    await page.clock.runFor(260);
    await expect(tooltip).toBeVisible();
    const firstPopupId = await tooltip.getAttribute('id');
    expect(firstPopupId).toBeTruthy();
    await expect(bellBtn).toHaveAttribute('aria-describedby', new RegExp(firstPopupId!));

    // 3. Moving across the gap into sibling trigger swaps text in place using the same popup.
    await page.mouse.move(center(settingsBox).x, center(settingsBox).y);
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toHaveAttribute('id', firstPopupId!);
    await expect(tooltip).toContainText(/settings|设置/i);
    await expect(settingsBtn).toHaveAttribute('aria-describedby', new RegExp(firstPopupId!));

    // 4. Leaving the group hides immediately; re-entering within 400ms shows immediately.
    await page.mouse.move(20, 200);
    await expect(tooltip).toHaveCount(0);

    await page.clock.runFor(150);
    await expect(tooltipContent).toHaveCount(0);
    await page.mouse.move(center(bellBox).x, center(bellBox).y);
    await expect(tooltip).toBeVisible();

    // 5. Leaving for more than 400ms restores the 500ms wait.
    await page.mouse.move(20, 200);
    await expect(tooltip).toHaveCount(0);
    await page.clock.runFor(100);
    await expect(tooltipContent).toHaveCount(0);
    await page.clock.runFor(420);

    await page.mouse.move(center(settingsBox).x, center(settingsBox).y);
    await page.clock.runFor(260);
    await expect(tooltip).toHaveCount(0);
    await page.clock.runFor(260);
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(/settings|设置/i);

    // 6. Pressing the trigger hides its label and keeps it hidden until the pointer leaves.
    await settingsBtn.click();
    await expect(tooltip).toHaveCount(0);
    await page.clock.runFor(100);
    await expect(tooltipContent).toHaveCount(0);
    await page.clock.runFor(550);
    await expect(tooltip).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  });

  test('keyboard focus shows labels immediately with aria-describedby and Escape closes them; group actions open on click only', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

    const settingsBtn = page.getByTestId('header-settings-btn');
    const tooltip = page.getByRole('tooltip');

    // Establish keyboard modality then focus trigger.
    await page.keyboard.press('Tab');
    await settingsBtn.focus();
    await expect(tooltip).toBeVisible({ timeout: 300 });
    await expect(tooltip).toContainText(/settings|设置/i);
    const popupId = await tooltip.getAttribute('id');
    expect(popupId).toBeTruthy();
    await expect(settingsBtn).toHaveAttribute('aria-describedby', new RegExp(popupId!));

    // Escape closes tooltip and keeps focus on trigger.
    await page.keyboard.press('Escape');
    await expect(tooltip).toHaveCount(0, { timeout: 500 });
    await expect(settingsBtn).toBeFocused();

    // Group row actions: hovering keeps count visible and never opens menu; clicking opens DropdownMenu.
    await page.getByTestId('create-group-btn').click();
    await page.getByTestId('group-name-input').fill('Hover Audit Group');
    const createRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/groups') && r.request().method() === 'POST'
    );
    await page.getByTestId('group-submit-btn').click();
    const groupId: string = (await (await createRespPromise).json()).group.id;

    await page.getByTestId(`group-select-${groupId}`).hover();
    await flushBrowserTasks(page);
    await expect(page.getByTestId(`group-count-${groupId}`)).toBeVisible();
    await expect(page.getByTestId(`group-edit-${groupId}`)).toHaveCount(0);

    await page.getByTestId(`group-actions-menu-${groupId}`).click();
    await expect(page.getByTestId(`group-add-child-${groupId}`)).toBeVisible();
    await expect(page.getByTestId(`group-edit-${groupId}`)).toBeVisible();
    await expect(page.getByTestId(`group-delete-${groupId}`)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId(`group-edit-${groupId}`)).toHaveCount(0);

    // Disabled tooltip wrapper reveals reason on keyboard focus in wizard Step 2 (artifact required).
    await page.getByTestId('open-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('Tooltip Focus Probe');
    await page.getByTestId('wizard-next-btn').click();
    await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
    await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();
    await expect(page.getByRole('heading', { name: 'Generate & deploy connector' })).toBeFocused();

    const nextWrapper = page.getByTestId('wizard-next-btn').locator('..');
    await page.keyboard.press('Tab');
    await nextWrapper.focus();
    await expect(tooltip).toBeVisible({ timeout: 500 });
    await expect(tooltip).toContainText(/Generate|生成/i);
    await page.keyboard.press('Escape');
    await expect(tooltip).toHaveCount(0, { timeout: 500 });

    expect(consoleErrors).toEqual([]);
  });

  test('touch environment reaches group actions and disabled tooltips without hover', async ({
    browser,
  }) => {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 800 },
      hasTouch: true,
    });
    const page = await context.newPage();

    try {
      await page.goto(server.baseURL);
      await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

      // Create a group and open its actions menu via tap without hover.
      await page.getByTestId('create-group-btn').tap();
      await page.getByTestId('group-name-input').fill('Touch Group');
      const createRespPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/groups') && r.request().method() === 'POST'
      );
      await page.getByTestId('group-submit-btn').tap();
      const groupId: string = (await (await createRespPromise).json()).group.id;

      const actionsTrigger = page.getByTestId(`group-actions-menu-${groupId}`);
      await expect(actionsTrigger).toBeVisible();
      await actionsTrigger.tap();
      await expect(page.getByTestId(`group-edit-${groupId}`)).toBeVisible();
      await expect(page.getByTestId(`group-delete-${groupId}`)).toBeVisible();

      // Close menu and verify tapping a disabled button wrapper on Step 2 toggles its tooltip label.
      await page.keyboard.press('Escape');
      await page.getByTestId('open-create-site-btn').tap();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await page.getByTestId('create-site-name').fill('Touch Probe');
      await page.getByTestId('wizard-next-btn').tap();
      await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
      await expect(page.getByTestId('wizard-next-btn')).toBeDisabled();

      const nextWrapper = page.getByTestId('wizard-next-btn').locator('..');
      await nextWrapper.tap();
      await expect(page.getByRole('tooltip')).toBeVisible({ timeout: 500 });
      await expect(page.getByRole('tooltip')).toContainText(/Generate|生成/i);
      await nextWrapper.tap();
      await expect(page.getByRole('tooltip')).toHaveCount(0, { timeout: 500 });
    } finally {
      await context.close();
    }
  });
});
