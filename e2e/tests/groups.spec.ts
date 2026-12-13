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

  const httpPort = await getFreePort();
  const mcpPort = await getFreePort();
  baseURL = `http://127.0.0.1:${httpPort}`;

  workspaceDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-groups-'));
  serverProc = spawn(
    binPath,
    [
      '-headless',
      '-static-dir', path.join(REPO_ROOT, 'frontend', 'dist'),
      '-workspace', workspaceDir,
      '-http-addr', `127.0.0.1:${httpPort}`,
      '-mcp-addr', `127.0.0.1:${mcpPort}`,
      '-secret-mode', 'file',
    ],
    { cwd: REPO_ROOT, stdio: 'pipe' }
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

test('Site Groups Tree E2E: Default group, nested tree, filtering, moving sites, rename & safe cascade delete', async ({ page }) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error') consoleErrors.push(m.text());
  });

  await page.goto(baseURL);
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

  // 1. Default group exists in sidebar tree and has no edit/delete actions
  await expect(page.getByTestId('site-group-tree')).toBeVisible();
  await expect(page.getByTestId('group-select-default')).toContainText('Default');
  await expect(page.getByTestId('group-count-default')).toHaveText('0');
  await expect(page.getByTestId('group-actions-menu-default')).toHaveCount(0);
  await expect(page.getByTestId('group-edit-default')).toHaveCount(0);
  await expect(page.getByTestId('group-delete-default')).toHaveCount(0);

  // 2. Create root application group "ERP Platform"
  const createErpPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/groups') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-group-btn').click();
  await expect(page.getByTestId('group-modal')).toBeVisible();
  await page.getByTestId('group-name-input').fill('ERP Platform');
  await page.getByTestId('group-submit-btn').click();
  const erpResp = await createErpPromise;
  expect(erpResp.status()).toBe(201);
  const erpGroupId: string = (await erpResp.json()).group.id;

  await expect(page.getByTestId(`group-select-${erpGroupId}`)).toContainText('ERP Platform');
  await expect(page.getByTestId('hub-page-title')).toContainText('ERP Platform');
  await expect(page.getByTestId('sites-card-title')).toHaveCount(0);

  // 3. Create nested subgroup "Order Service" under "ERP Platform"
  const createOrderPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/groups') && r.request().method() === 'POST'
  );
  await page.getByTestId('new-subgroup-header-btn').click();
  await expect(page.getByTestId('group-parent-select')).toHaveValue(erpGroupId);
  await page.getByTestId('group-name-input').fill('Order Service');
  await page.getByTestId('group-submit-btn').click();
  const orderResp = await createOrderPromise;
  expect(orderResp.status()).toBe(201);
  const orderGroupId: string = (await orderResp.json()).group.id;

  // Parent group auto-expanded to reveal child group
  await expect(page.getByTestId(`group-children-${erpGroupId}`)).toBeVisible();
  await expect(page.getByTestId(`group-select-${orderGroupId}`)).toContainText('Order Service');
  await expect(page.getByTestId('hub-page-title')).toContainText('ERP Platform / Order Service');
  await expect(page.locator('nav[aria-label="Group breadcrumb"]')).toHaveCount(0);

  const tree = page.getByTestId('site-group-tree');
  await expect(tree).toHaveAttribute('role', 'tree');
  await expect(tree).toHaveAttribute('aria-label', 'Site groups');
  const defaultTreeItem = page.getByTestId('group-tree-node-default');
  const erpTreeItem = page.getByTestId(`group-tree-node-${erpGroupId}`);
  const orderTreeItem = page.getByTestId(`group-tree-node-${orderGroupId}`);
  await expect(defaultTreeItem).toHaveAttribute('role', 'treeitem');
  await expect(defaultTreeItem).toHaveAttribute('aria-level', '1');
  await expect(defaultTreeItem).toHaveAttribute('aria-posinset', '1');
  await expect(defaultTreeItem).toHaveAttribute('aria-setsize', '2');
  await expect(defaultTreeItem).toHaveAttribute('aria-selected', 'false');
  await expect(erpTreeItem).toHaveAttribute('role', 'treeitem');
  await expect(erpTreeItem).toHaveAttribute('aria-level', '1');
  await expect(erpTreeItem).toHaveAttribute('aria-posinset', '2');
  await expect(erpTreeItem).toHaveAttribute('aria-setsize', '2');
  await expect(erpTreeItem).toHaveAttribute('aria-expanded', 'true');
  await expect(erpTreeItem).toHaveAttribute('aria-selected', 'false');
  await expect(page.getByTestId(`group-children-${erpGroupId}`)).toHaveAttribute('role', 'group');
  await expect(orderTreeItem).toHaveAttribute('role', 'treeitem');
  await expect(orderTreeItem).toHaveAttribute('aria-level', '2');
  await expect(orderTreeItem).toHaveAttribute('aria-posinset', '1');
  await expect(orderTreeItem).toHaveAttribute('aria-setsize', '1');
  await expect(orderTreeItem).toHaveAttribute('aria-selected', 'true');
  await expect(orderTreeItem).not.toHaveAttribute('aria-expanded');

  const visibleNestedButtons = await tree.evaluate((root) =>
    Array.from(root.querySelectorAll('[role="treeitem"] button')).filter((el) =>
      el.checkVisibility()
    ).length
  );
  expect(visibleNestedButtons).toBe(0);

  await erpTreeItem.focus();
  await expect(erpTreeItem).toHaveAttribute('tabindex', '0');
  await page.keyboard.press('ArrowDown');
  await expect(orderTreeItem).toBeFocused();
  await expect(orderTreeItem).toHaveAttribute('tabindex', '0');
  await expect(erpTreeItem).toHaveAttribute('tabindex', '-1');
  await page.keyboard.press('ArrowUp');
  await expect(erpTreeItem).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(orderTreeItem).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(erpTreeItem).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(erpTreeItem).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByTestId(`group-children-${erpGroupId}`)).toHaveCount(0);
  await page.keyboard.press('ArrowRight');
  await expect(erpTreeItem).toHaveAttribute('aria-expanded', 'true');
  await expect(erpTreeItem).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(orderTreeItem).toBeFocused();
  await page.keyboard.press('Home');
  await expect(defaultTreeItem).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(defaultTreeItem).toHaveAttribute('aria-selected', 'true');
  await expect(orderTreeItem).toHaveAttribute('aria-selected', 'false');
  await page.keyboard.press('End');
  await expect(orderTreeItem).toBeFocused();
  await page.keyboard.press('Space');
  await expect(orderTreeItem).toHaveAttribute('aria-selected', 'true');

  // Helper to create a site via UI wizard
  async function createSiteViaModal(name: string, expectedGroupId: string) {
    await page.getByTestId('open-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await expect(page.getByTestId('create-site-group')).toHaveValue(expectedGroupId);
    await page.getByTestId('create-site-name').fill(name);
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('create-site-copy-script')).toBeVisible();
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
    const createSitePromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const res = await createSitePromise;
    expect(res.status()).toBe(201);
    return (await res.json()).site.id as string;
  }

  // 4. Create two sites inside "Order Service"
  const orderApiId = await createSiteViaModal('Order API', orderGroupId);
  const orderAdminId = await createSiteViaModal('Order Admin', orderGroupId);

  // Switch to Default group and create one site there
  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId('empty-group-hint')).toBeVisible();
  const legacySiteId = await createSiteViaModal('Legacy Portal', 'default');

  // Verify recursive counts in sidebar tree
  await expect(page.getByTestId('group-count-default')).toHaveText('1');
  await expect(page.getByTestId(`group-count-${orderGroupId}`)).toHaveText('2');
  await expect(page.getByTestId(`group-count-${erpGroupId}`)).toHaveText('2');

  // Sidebar only lists group hierarchy (not individual site leaf items); selecting a group shows its sites in the table
  await expect(page.getByTestId(`group-toggle-${orderGroupId}`)).toHaveAttribute('data-disabled', 'true');
  await expect(page.getByTestId(`tree-site-${orderApiId}`)).toHaveCount(0);
  await expect(page.getByTestId(`tree-site-${orderAdminId}`)).toHaveCount(0);
  await page.getByTestId(`group-select-${orderGroupId}`).click();
  await expect(page.getByTestId(`site-row-${orderApiId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${orderAdminId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${legacySiteId}`)).toHaveCount(0);

  // Verify filtering by parent group shows descendant sites, while Default only shows Legacy Portal
  await page.getByTestId(`group-select-${erpGroupId}`).click();
  await expect(page.getByTestId(`site-row-${orderApiId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${orderAdminId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${legacySiteId}`)).toHaveCount(0);

  // Switch to Home -> all 3 sites visible
  await page.getByTestId('nav-home').click();
  await expect(page.getByTestId(`site-row-${orderApiId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${orderAdminId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${legacySiteId}`)).toBeVisible();

  // 5. Move Legacy Portal into ERP Platform via Edit Site modal (from row actions menu)
  await page.getByTestId(`site-actions-menu-${legacySiteId}`).click();
  await page.getByTestId(`edit-site-${legacySiteId}`).click();
  await expect(page.getByTestId('edit-site-modal')).toBeVisible();
  await page.getByTestId('create-site-group').selectOption(erpGroupId);
  const patchSitePromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${legacySiteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId('create-site-submit').click();
  expect((await patchSitePromise).status()).toBe(200);

  await expect(page.getByTestId('group-count-default')).toHaveText('0');
  await expect(page.getByTestId(`group-count-${erpGroupId}`)).toHaveText('3');

  // 5b. Drag and drop Legacy Portal back to Default group via sidebar tree
  const dragMovePromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${legacySiteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId(`site-row-${legacySiteId}`).dragTo(page.getByTestId('group-select-default'));
  expect((await dragMovePromise).status()).toBe(200);
  await expect(page.getByTestId('group-count-default')).toHaveText('1');
  await expect(page.getByTestId(`group-count-${erpGroupId}`)).toHaveText('2');

  // Drag it back into ERP Platform so all 3 sites are tested in cascade delete below
  const dragBackPromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${legacySiteId}`) && r.request().method() === 'PATCH'
  );
  await page.getByTestId(`site-row-${legacySiteId}`).dragTo(page.getByTestId(`group-select-${erpGroupId}`));
  expect((await dragBackPromise).status()).toBe(200);
  await expect(page.getByTestId('group-count-default')).toHaveText('0');
  await expect(page.getByTestId(`group-count-${erpGroupId}`)).toHaveText('3');

  // 6. Rename Order Service -> Checkout Service via sidebar click menu
  await page.getByTestId(`group-actions-menu-${orderGroupId}`).click();
  await page.getByTestId(`group-edit-${orderGroupId}`).click();
  await expect(page.getByTestId('group-modal')).toBeVisible();
  await page.getByTestId('group-name-input').fill('Checkout Service');
  await page.getByTestId('group-submit-btn').click();
  await expect(page.getByTestId(`group-select-${orderGroupId}`)).toContainText('Checkout Service');

  // 7. Delete ERP Platform (cascade) -> sites are preserved and safely moved to Default
  await page.getByTestId(`group-actions-menu-${erpGroupId}`).click();
  await page.getByTestId(`group-delete-${erpGroupId}`).click();
  await expect(page.getByTestId('delete-group-modal')).toBeVisible();
  await expect(page.getByTestId('delete-group-modal')).toContainText('1 nested subgroup');
  await expect(page.getByTestId('delete-group-modal')).toContainText('3 sites inside will be moved safely to the Default group');
  await page.getByTestId('confirm-delete-group-btn').click();

  await expect(page.getByTestId(`group-tree-node-${erpGroupId}`)).toHaveCount(0);
  await expect(page.getByTestId(`group-tree-node-${orderGroupId}`)).toHaveCount(0);
  await expect(page.getByTestId('group-count-default')).toHaveText('3');

  // Verify all 3 sites are intact under Default group
  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId(`site-row-${orderApiId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${orderAdminId}`)).toBeVisible();
  await expect(page.getByTestId(`site-row-${legacySiteId}`)).toBeVisible();

  expect(consoleErrors).toEqual([]);
});

test('Toast renders on the topmost layer above modal dialogs (e.g. New Site)', async ({ page }) => {
  await page.goto(baseURL);
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('Toast Probe');
  await wizardNext(page);
  await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();

  // Trigger a toast inside the open New Site modal via Generate + Download Script
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  expect((await previewPromise).ok()).toBeTruthy();
  await page.getByTestId('create-site-download-script').click();

  const toastContainer = page.getByTestId('toast-container');
  const toastItem = toastContainer.locator('[data-sonner-toast]').first();
  await expect(toastItem).toBeVisible();

  // Verify the toast finishes sliding in and is genuinely the topmost hit-test target above Dialog overlay/content
  await expect
    .poll(async () =>
      toastItem.evaluate((item) => {
        const rect = item.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0 || rect.bottom > window.innerHeight) return false;
        const topEl = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
        return Boolean(topEl && item.contains(topEl));
      })
    )
    .toBe(true);

  // Toast should not render a close button, interacting with it must keep the modal open, and it should auto-dismiss
  await expect(toastItem.locator('[data-close-button]')).toHaveCount(0);
  await toastItem.click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.mouse.move(0, 0);
  await expect(toastContainer.locator('[data-sonner-toast]')).toHaveCount(0, { timeout: 6000 });
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
});
