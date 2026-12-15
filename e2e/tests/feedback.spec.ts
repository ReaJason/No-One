import { test, expect } from '@playwright/test';
import { execFileSync, spawn, ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

import { wizardNext } from './helpers/siteWizard';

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
      lastError = new Error(`HTTP ${r.status}`);
    } catch (err) {
      lastError = err;
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`NoOne headless server did not become ready at ${url}: ${String(lastError)}`);
}

test.beforeAll(async () => {
  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-feedback-'));
  const port = await getFreePort();
  baseURL = `http://127.0.0.1:${port}`;

  const binPath = path.join(workspaceDir, 'noone-desktop-e2e');
  execFileSync('go', ['build', '-tags', 'nogui', '-o', binPath, './cmd/noone-desktop'], {
    cwd: REPO_ROOT,
    env: { ...process.env, CGO_ENABLED: '0' },
    stdio: 'pipe',
  });

  serverProc = spawn(
    binPath,
    [
      '-headless',
      '-secret-mode',
      'file',
      '-workspace',
      workspaceDir,
      '-http-addr',
      `127.0.0.1:${port}`,
      '-static-dir',
      path.join(REPO_ROOT, 'frontend/dist'),
    ],
    {
      cwd: REPO_ROOT,
      stdio: 'pipe',
    }
  );

  await waitForServer(baseURL);
});

test.afterAll(async () => {
  if (serverProc && !serverProc.killed) {
    serverProc.kill('SIGTERM');
  }
  if (workspaceDir) {
    fs.rmSync(workspaceDir, { recursive: true, force: true });
  }
});

async function createSiteViaWizard(
  page: import('@playwright/test').Page,
  name: string,
  endpoint?: string
): Promise<string> {
  const createBtn = page.getByTestId('open-create-site-btn').or(page.getByTestId('onboarding-create-site-btn'));
  await createBtn.first().click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill(name);
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();

  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  expect((await previewPromise).ok()).toBeTruthy();

  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
  if (endpoint) {
    await page.getByTestId('create-site-endpoint').fill(endpoint);
  }
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-review')).toBeVisible();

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
  const consoleErrors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error' && !msg.text().includes('502 (Bad Gateway)')) {
      consoleErrors.push(msg.text());
    }
  });
  page.on('pageerror', (err) => consoleErrors.push(err.message));

  await page.goto(baseURL);
  await expect(page.getByTestId('notification-bell-btn')).toBeVisible();

  // Persistent screen reader status region is mounted even before any toast appears
  const liveRegion = page.locator('[role="status"][aria-live="polite"]').first();
  await expect(liveRegion).toBeAttached();

  // Create a site pointing to an unreachable loopback port so Ping fails predictably
  const deadPort = await getFreePort();
  const siteId = await createSiteViaWizard(page, 'Alpha Feedback', `http://127.0.0.1:${deadPort}/dead.php`);

  // Verify Action Toast geometry & concentric radii after site creation
  const toastContainer = page.getByTestId('toast-container');
  const toastItem = toastContainer.locator('[data-sonner-toast]').first();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toHaveAttribute('data-toast-kind', 'action');

  // Wait for 500ms enter animation (scale 0.96 -> 1) to settle before asserting exact 40px geometry
  await expect
    .poll(async () =>
      toastItem.evaluate((el) => Math.round(el.getBoundingClientRect().height))
    )
    .toBe(40);

  const geometry = await toastItem.evaluate((el) => {
    const rect = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return {
      top: Math.round(rect.top),
      height: Math.round(rect.height),
      borderRadius: cs.borderRadius,
      centerDelta: Math.abs(rect.left + rect.width / 2 - window.innerWidth / 2),
    };
  });
  expect(geometry.height).toBe(40);
  expect(geometry.top).toBeGreaterThanOrEqual(48);
  expect(geometry.top).toBeLessThanOrEqual(72);
  expect(geometry.borderRadius).toBe('16px');
  expect(geometry.centerDelta).toBeLessThan(8);

  // Escape dismisses focused toast
  await toastItem.focus();
  await page.keyboard.press('Escape');
  await expect(toastContainer.locator('[data-sonner-toast]')).toHaveCount(0, { timeout: 3000 });

  // Single-site Ping failure must NOT show an error toast; status updates inline to offline with error summary
  const row = page.getByTestId(`site-row-${siteId}`);
  await expect(row).toBeVisible();
  const checkResp = page.waitForResponse(
    (r) => r.url().includes(`/api/sites/${siteId}/check`) && r.request().method() === 'POST'
  );
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`ping-site-${siteId}`).click();
  await checkResp;
  await expect(page.getByTestId(`site-status-${siteId}`)).toContainText(/Offline|离线/);
  await expect(toastContainer.locator('[data-sonner-toast][data-toast-tone="error"]')).toHaveCount(0);

  // Batch Check All shows Progress Toast -> morphs in place to completion with View issues action
  const checkAllBtn = page.getByTestId('check-all-sites-btn');
  await checkAllBtn.click();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toContainText(/0\/1|reachable|可达/, { timeout: 8000 });

  // Dismiss current toast before testing Archive + Undo
  await toastItem.focus();
  await page.keyboard.press('Escape');
  await expect(toastContainer.locator('[data-sonner-toast]')).toHaveCount(0, { timeout: 3000 });

  // Archive site -> Undo Action Toast appears with countdown -> click Undo -> morphs to restored & site is active again
  await page.getByTestId(`site-actions-menu-${siteId}`).click();
  await page.getByTestId(`archive-site-${siteId}`).click();
  await expect(toastItem).toBeVisible();
  await expect(toastItem).toHaveAttribute('data-toast-kind', 'action');
  const undoBtn = toastItem.getByRole('button', { name: /Undo|撤销/ });
  await expect(undoBtn).toBeVisible();
  await undoBtn.click();

  // After Undo, toast morphs in place to restored confirmation and site status is no longer archived
  await expect(toastItem).toHaveAttribute('data-toast-kind', 'status', { timeout: 4000 });
  await expect(page.getByTestId(`site-status-${siteId}`)).not.toContainText(/Archived|已归档/);

  // MCP Site Permission modal: past expiry shows inline FieldError without error toast
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await page.getByTestId(`edit-mcp-site-perm-${siteId}`).click();
  await page.getByTestId('mcp-site-expires-at').fill('2020-01-01T00:00');
  await expect(page.getByTestId('mcp-expires-field-error')).toBeVisible();
  await page.getByTestId('mcp-site-perm-submit').click();
  await expect(toastContainer.locator('[data-sonner-toast][data-toast-tone="error"]')).toHaveCount(0);
  await page.keyboard.press('Escape');

  // Verify NotificationBell inbox opens cleanly and dark mode + mobile viewport have zero overflow
  await page.getByTestId('notification-bell-btn').click();
  await expect(page.getByTestId('notification-inbox')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('notification-inbox')).toBeHidden();

  // Dark mode + reduced motion + mobile layout check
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
  const consoleErrors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error' && !msg.text().includes('502 (Bad Gateway)')) {
      consoleErrors.push(msg.text());
    }
  });
  page.on('pageerror', (err) => consoleErrors.push(err.message));

  await page.goto(baseURL);
  const deadPort = await getFreePort();
  await createSiteViaWizard(page, 'Notif Probe', `http://127.0.0.1:${deadPort}/dead.php`);

  // Simulate hidden page during Check All so a real requiresDecision notification is raised
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
  });
  await page.getByTestId('check-all-sites-btn').click();

  const notifStack = page.getByTestId('notification-stack');
  const cards = notifStack.locator('[data-notification-card]');
  await expect(cards).toHaveCount(1, { timeout: 8000 });

  // Bell count & page title both show waiting count (1)
  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  await expect.poll(() => page.title()).toMatch(/^\(1\) NoOne/);

  // Hover card to reveal macOS top-left close button and dismiss from screen
  const firstCard = cards.first();
  await firstCard.hover();
  await firstCard.locator('[data-testid^="notification-close-"]').click();
  await expect(cards).toHaveCount(0, { timeout: 3000 });

  // Because the notification requires decision (unreachable site), it stays in the bell inbox even after clearing from screen
  await expect(page.getByTestId('notification-bell-count')).toHaveText('1');
  await page.getByTestId('notification-bell-btn').click();
  const inbox = page.getByTestId('notification-inbox');
  await expect(inbox).toBeVisible();
  await expect(inbox.locator('[data-testid^="notification-inbox-item-"]')).toHaveCount(1);

  // Clicking the action button inside inbox handles the notification and clears the waiting count
  await inbox.getByRole('button', { name: /View issues|查看异常/ }).click();
  await expect(page.getByTestId('notification-bell-count')).toHaveCount(0);
  await expect.poll(() => page.title()).toBe('NoOne');

  expect(consoleErrors).toEqual([]);
});
