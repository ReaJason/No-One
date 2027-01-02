import { expect, test, type Page } from '@playwright/test';

import {
  loadNodeMiddleware,
  startInProcessNodeTarget,
  type InProcessNodeTarget,
} from './helpers/nodeMiddleware';
import { allocateFreePort, startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  attachConsoleErrorCollector,
  openCreateSiteWizard,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let baseURL = '';

const ignore502 = (text: string) => text.includes('502 (Bad Gateway)');

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-feedback-');
  baseURL = server.baseURL;
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

async function createSiteViaWizard(page: Page, name: string, endpoint?: string): Promise<string> {
  await openCreateSiteWizard(page);
  await page.getByTestId('create-site-name').fill(name);
  if (endpoint) {
    await page.getByTestId('create-site-endpoint').fill(endpoint);
  }

  const createRespPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const createResp = await createRespPromise;
  expect(createResp.ok()).toBeTruthy();
  const body = (await createResp.json()) as { site: { id: string } };
  await expect(page.getByTestId('create-site-modal')).toBeHidden();
  return body.site.id;
}

test('Toast geometry, Undo archive restore, Ping inline error, and MCP field validation', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);
  await expect(page.getByTestId('notification-bell-btn')).toBeVisible();

  const liveRegion = page.locator('[role="status"][aria-live="polite"]').first();
  await expect(liveRegion).toBeAttached();

  const deadPort = await allocateFreePort();
  const siteId = await createSiteViaWizard(
    page,
    'Alpha Feedback',
    `http://127.0.0.1:${deadPort}/dead.php`
  );

  const toastContainer = page.getByTestId('toast-container');
  const toastItem = toastContainer.locator('[data-sonner-toast]').first();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toHaveAttribute('data-toast-kind', 'action');

  // Wait for enter animation (scale 0.96 -> 1) to settle before asserting 40px geometry.
  await expect
    .poll(async () => toastItem.evaluate((el) => Math.round(el.getBoundingClientRect().height)))
    .toBe(40);

  const geometry = await toastItem.evaluate((el) => {
    const rect = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return {
      bottomOffset: Math.round(window.innerHeight - rect.bottom),
      rightOffset: Math.round(window.innerWidth - rect.right),
      height: Math.round(rect.height),
      borderRadius: cs.borderRadius,
    };
  });
  expect(geometry.height).toBe(40);
  expect(geometry.bottomOffset).toBeGreaterThanOrEqual(12);
  expect(geometry.bottomOffset).toBeLessThanOrEqual(24);
  expect(geometry.rightOffset).toBeGreaterThanOrEqual(12);
  expect(geometry.rightOffset).toBeLessThanOrEqual(24);
  expect(geometry.borderRadius).toBe('16px');

  await toastItem.focus();
  await page.keyboard.press('Escape');
  await expect(toastContainer.locator('[data-sonner-toast]')).toHaveCount(0, { timeout: 3000 });

  const row = page.getByTestId(`site-row-${siteId}`);
  await expect(row).toBeVisible();
  const checkResp = page.waitForResponse(
    (r) => r.url().includes(`/api/sites/${siteId}/check`) && r.request().method() === 'POST'
  );
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`ping-site-${siteId}`).click();
  await checkResp;
  await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Offline|离线/);
  await expect(toastContainer.locator('[data-sonner-toast][data-toast-tone="error"]')).toHaveCount(
    0
  );

  await page.getByTestId('check-all-sites-btn').click();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toContainText(/0\/1|reachable|可达/, { timeout: 8000 });

  await toastItem.focus();
  await page.keyboard.press('Escape');
  await expect(toastContainer.locator('[data-sonner-toast]')).toHaveCount(0, { timeout: 3000 });

  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`archive-site-${siteId}`).click();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toHaveAttribute('data-toast-kind', 'action');
  const undoBtn = toastItem.getByRole('button', { name: /Undo|撤销/ });
  await expect(undoBtn).toBeVisible();
  await undoBtn.click();

  await expect(toastItem).toHaveAttribute('data-toast-kind', 'status', { timeout: 4000 });
  await expect(page.getByTestId(`site-status-${siteId}`)).not.toContainText(/Archived|已归档/);

  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await page.getByTestId(`edit-mcp-site-perm-${siteId}`).click();
  await page.getByTestId('mcp-site-expires-at').fill('2020-01-01T00:00');
  await expect(page.getByTestId('mcp-expires-field-error')).toBeVisible();
  await page.getByTestId('mcp-site-perm-submit').click();
  await expect(toastContainer.locator('[data-sonner-toast][data-toast-tone="error"]')).toHaveCount(
    0
  );
  await page.keyboard.press('Escape');

  await page.getByTestId('notification-bell-btn').click();
  await expect(page.getByTestId('notification-inbox')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('notification-inbox')).toBeHidden();

  await page.getByTestId('nav-home').click();
  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByTestId('notification-bell-btn').click();
  await expect(page.getByTestId('notification-inbox')).toBeVisible();
  const noOverflow = await page.evaluate(
    () => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1
  );
  expect(noOverflow).toBe(true);
  await page.keyboard.press('Escape');

  expect(consoleErrors).toEqual([]);
});

test('Notification stack arrival, title count, bell inbox persistence and clear all', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page, { ignore: ignore502 });

  await page.goto(baseURL);
  const deadPort = await allocateFreePort();
  await createSiteViaWizard(page, 'Notif Probe', `http://127.0.0.1:${deadPort}/dead.php`);

  // Simulate hidden page so Check All raises a requiresDecision notification.
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
  });
  await page.getByTestId('check-all-sites-btn').click();

  const notifStack = page.getByTestId('notification-stack');
  const cards = notifStack.locator('[data-notification-card]');
  await expect(cards).toHaveCount(1, { timeout: 8000 });

  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  await expect.poll(() => page.title()).toBe('(1) Home - NoOne');

  const firstCard = cards.first();
  await firstCard.hover();
  await firstCard.locator('[data-testid^="notification-close-"]').click();
  await expect(cards).toHaveCount(0, { timeout: 3000 });

  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  await page.getByTestId('notification-bell-btn').click();
  const inbox = page.getByTestId('notification-inbox');
  await expect(inbox).toBeVisible();
  await expect(inbox.locator('[data-testid^="notification-inbox-item-"]')).toHaveCount(1);

  await inbox.getByRole('button', { name: /View issues|查看异常/ }).click();
  await expect(page.getByTestId('notification-bell-count')).toHaveCount(0);
  await expect.poll(() => page.title()).toBe('Home - NoOne');

  await page.getByTestId('check-all-sites-btn').click();
  await expect(cards).toHaveCount(1, { timeout: 8000 });
  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  // The first notification card floats over the top-right actions bar, so activate Check All via keyboard.
  await page.getByTestId('check-all-sites-btn').focus();
  await page.keyboard.press('Enter');
  await expect(cards).toHaveCount(2, { timeout: 8000 });
  await expect(page.getByTestId('notification-bell-count')).toHaveText('2');
  await expect.poll(() => page.title()).toBe('(2) Home - NoOne');

  // Move pointer away first so hovering the stacked card fires a fresh pointerenter event.
  await page.mouse.move(0, 0);
  await cards.first().hover();
  const clearAllBtn = page.getByTestId('notification-clear-all-btn');
  await expect(clearAllBtn).toBeVisible();
  await clearAllBtn.click();
  await expect(cards).toHaveCount(0, { timeout: 3000 });
  await expect(page.getByTestId('notification-bell-count')).toHaveText('2');

  await page.getByTestId('notification-bell-btn').click();
  await expect(inbox).toBeVisible();
  const inboxItems = inbox.locator('[data-testid^="notification-inbox-item-"]');
  await expect(inboxItems).toHaveCount(3);
  await inboxItems
    .nth(0)
    .getByRole('button', { name: /View issues|查看异常/ })
    .click();
  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  await page.getByTestId('notification-bell-btn').click();
  await expect(inbox).toBeVisible();
  await inboxItems
    .nth(1)
    .getByRole('button', { name: /View issues|查看异常/ })
    .click();
  await expect(page.getByTestId('notification-bell-count')).toHaveCount(0);
  await expect.poll(() => page.title()).toBe('Home - NoOne');

  await page.getByTestId('notification-bell-btn').click();
  await expect(inbox).toBeVisible();
  await inbox.getByRole('button', { name: /Clear handled|清除已处理/ }).click();
  await expect(inboxItems).toHaveCount(0);

  expect(consoleErrors).toEqual([]);
});

test('Site connection failure from site window and edit modal syncs table status from Connected to Offline', async ({
  context,
  page,
}) => {
  const consoleErrors: string[] = [];
  const collectErrors = (target: Page) => {
    target.on('console', (msg) => {
      if (msg.type() === 'error' && !ignore502(msg.text())) {
        consoleErrors.push(msg.text());
      }
    });
    target.on('pageerror', (err) => consoleErrors.push(err.message));
  };
  collectErrors(page);

  await page.goto(baseURL);
  await expect(page.getByTestId('notification-bell-btn')).toBeVisible();

  const targetPort = await allocateFreePort();
  const endpoint = `http://127.0.0.1:${targetPort}/noone`;

  await openGenerator(page);
  await selectWizardRuntime(page, 'nodejs');

  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewPromise;
  expect(previewResp.ok()).toBeTruthy();
  const previewBody = (await previewResp.json()) as { script: { content: string } };
  const middleware = loadNodeMiddleware(previewBody.script.content, 'sync-target-middleware.cjs');

  let target: InProcessNodeTarget | null = null;
  const startTarget = async () => {
    target = await startInProcessNodeTarget({ port: targetPort, pathname: '/noone' });
    target.setMiddleware(middleware);
  };
  const stopTarget = async () => {
    if (!target) return;
    const current = target;
    target = null;
    await current.stop();
  };

  try {
    await startTarget();

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('Sync Target Node');
    await page.getByTestId('create-site-endpoint').fill(endpoint);

    const createRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createRespPromise;
    expect(createResp.ok()).toBeTruthy();
    const created = (await createResp.json()) as { site: { id: string } };
    const siteId = created.site.id;
    await expect(page.getByTestId('create-site-modal')).toBeHidden();
    await page.getByTestId('nav-home').click();

    const [connectedPage] = await Promise.all([
      context.waitForEvent('page'),
      page.getByTestId(`enter-site-${siteId}`).click(),
    ]);
    collectErrors(connectedPage);
    await expect(connectedPage.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Connected|已连接/);
    await connectedPage.close();

    await stopTarget();
    const [failedPage] = await Promise.all([
      context.waitForEvent('page'),
      page.getByTestId(`enter-site-${siteId}`).click(),
    ]);
    collectErrors(failedPage);
    await expect(failedPage.getByTestId('site-connect-failed')).toBeVisible({ timeout: 15_000 });
    await expect(failedPage.getByTestId(`site-status-${siteId}`)).toContainText(/Offline|离线/);
    await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Offline|离线/, {
      timeout: 8000,
    });
    await failedPage.close();

    await page.bringToFront();
    await startTarget();
    await expect(async () => {
      const pingItem = page.getByTestId(`ping-site-${siteId}`);
      if (!(await pingItem.isVisible())) {
        await page.getByTestId(`site-actions-menu-${siteId}`).click();
      }
      await pingItem.click({ timeout: 2000 });
    }).toPass({ timeout: 15_000 });
    await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Connected|已连接/, {
      timeout: 10_000,
    });

    await stopTarget();
    await expect(async () => {
      const editItem = page.getByTestId(`edit-site-${siteId}`);
      if (!(await editItem.isVisible())) {
        await page.getByTestId(`site-actions-menu-${siteId}`).click();
      }
      await editItem.click({ timeout: 2000 });
    }).toPass({ timeout: 15_000 });
    await expect(page.getByTestId('edit-site-modal')).toBeVisible();
    await page.getByTestId('create-site-test-btn').click();
    await expect(page.getByTestId('create-site-test-error')).toBeVisible({ timeout: 10_000 });
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('edit-site-modal')).toBeHidden();
    await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Offline|离线/, {
      timeout: 8000,
    });
  } finally {
    await stopTarget();
  }

  expect(consoleErrors).toEqual([]);
});
