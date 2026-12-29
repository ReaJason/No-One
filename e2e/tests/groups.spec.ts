import { test, expect } from '@playwright/test';

import { readDownloadBuffer } from './helpers/downloads';
import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import { attachConsoleErrorCollector, openGenerator } from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let baseURL = '';

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-groups-');
  baseURL = server.baseURL;
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('Site Groups Tree E2E: Default group, nested tree, filtering, moving sites, rename & safe cascade delete', async ({
  page,
}) => {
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

  const visibleNestedButtons = await tree.evaluate(
    (root) =>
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

  // Helper to create a site via single-step pairing modal
  async function createSiteViaModal(name: string, expectedGroupId: string) {
    await page.getByTestId('open-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await expect(page.getByTestId('create-site-group')).toHaveValue(expectedGroupId);
    await page.getByTestId('create-site-name').fill(name);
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
  await expect(page.getByTestId(`group-toggle-${orderGroupId}`)).toHaveAttribute(
    'data-disabled',
    'true'
  );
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
  await page
    .getByTestId(`site-row-${legacySiteId}`)
    .dragTo(page.getByTestId('group-select-default'));
  expect((await dragMovePromise).status()).toBe(200);
  await expect(page.getByTestId('group-count-default')).toHaveText('1');
  await expect(page.getByTestId(`group-count-${erpGroupId}`)).toHaveText('2');

  // Drag it back into ERP Platform so all 3 sites are tested in cascade delete below
  const dragBackPromise = page.waitForResponse(
    (r) => r.url().endsWith(`/api/sites/${legacySiteId}`) && r.request().method() === 'PATCH'
  );
  await page
    .getByTestId(`site-row-${legacySiteId}`)
    .dragTo(page.getByTestId(`group-select-${erpGroupId}`));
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
  await expect(page.getByTestId('delete-group-modal')).toContainText(
    '3 sites inside will be moved safely to the Default group'
  );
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
  await openGenerator(page);

  // Trigger a toast via Generate + Download Script in Generator
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  expect((await previewPromise).ok()).toBeTruthy();

  // Pre-warm the lazy-loaded CreateSiteModal chunk so opening it while a short-lived toast is active is instantaneous under CI CPU load
  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('create-site-modal')).toBeHidden();

  const toastContainer = page.getByTestId('toast-container');
  const toastItem = toastContainer.locator('[data-sonner-toast]').first();

  // Trigger download toast and immediately open pre-warmed Create Site modal while toast is visible to verify topmost z-index layering
  await page.getByTestId('create-site-download-script').click();
  await expect(toastItem).toBeVisible();
  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(toastItem).toBeVisible();

  // Verify the toast finishes sliding in and is genuinely the topmost hit-test target above Dialog overlay/content
  await expect
    .poll(async () =>
      toastItem.evaluate((item) => {
        const rect = item.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0 || rect.bottom > window.innerHeight) return false;
        const topEl = document.elementFromPoint(
          rect.left + rect.width / 2,
          rect.top + rect.height / 2
        );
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

test('Bulk selection clears across groups, warns on filter-hidden targets, preserves search across groups, and handles partial failures', async ({
  page,
}) => {
  await page.goto(baseURL);
  const client = await createSessionClient(baseURL);

  const createGroup = async (name: string) => {
    const r = await client.json<{ group: { id: string } }>('POST', '/api/groups', { name });
    expect(r.ok).toBeTruthy();
    return r.data.group.id;
  };
  const createSite = async (name: string, groupId: string, runtime: string) => {
    const r = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name,
      group_id: groupId,
      runtime,
    });
    expect(r.ok).toBeTruthy();
    return r.data.site.id;
  };

  const grpAlpha = await createGroup('Alpha Bulk Group');
  const grpBeta = await createGroup('Beta Bulk Group');
  const alphaPhp = await createSite('Alpha PHP Target', grpAlpha, 'php');
  const alphaNode = await createSite('Alpha Node Target', grpAlpha, 'nodejs');
  const betaUnique = await createSite('Beta Unique Beacon', grpBeta, 'php');

  await page.reload();
  await expect(page.getByTestId(`group-select-${grpAlpha}`)).toBeVisible();

  // Select a site in Alpha, switch to Beta -> selection must clear so Alpha site cannot be deleted blindly
  await page.getByTestId(`group-select-${grpAlpha}`).click();
  await page.getByTestId(`site-select-${alphaPhp}`).click();
  await expect(page.getByTestId('sites-bulk-toolbar')).toBeVisible();

  await page.getByTestId(`group-select-${grpBeta}`).click();
  await expect(page.getByTestId('sites-bulk-toolbar')).toHaveCount(0);

  // Search for a Beta site while inside Alpha -> "Search all sites" preserves query and displays matching site
  await page.getByTestId(`group-select-${grpAlpha}`).click();
  await page.getByTestId('sites-search-input').fill('Beta Unique Beacon');
  await expect(page.getByTestId('empty-filtered-sites-hint')).toBeVisible();
  await page
    .getByTestId('empty-filtered-sites-hint')
    .getByRole('button', { name: /Search all sites|在全部站点中搜索/ })
    .click();
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('sites-search-input')).toHaveValue('Beta Unique Beacon');
  await expect(page.getByTestId(`site-row-${betaUnique}`)).toBeVisible();

  // Return to Alpha, select both sites, filter to hide alphaNode -> bulk bar and delete modal must warn about hidden selection
  await page.getByTestId(`group-select-${grpAlpha}`).click();
  await page.getByTestId(`site-select-${alphaPhp}`).click();
  await page.getByTestId(`site-select-${alphaNode}`).click();
  await page.getByTestId('sites-runtime-filter').selectOption('php');
  await expect(page.getByTestId('sites-bulk-hidden-count')).toContainText('1');

  await page
    .getByTestId('sites-bulk-toolbar')
    .getByRole('button', { name: /Delete|删除/ })
    .click();
  await expect(page.getByTestId('bulk-delete-sites-modal')).toBeVisible();
  await expect(page.getByTestId('bulk-delete-hidden-warning')).toContainText('1');
  await expect(page.getByTestId('bulk-delete-target-list')).toContainText('Alpha PHP Target');
  await expect(page.getByTestId('bulk-delete-target-list')).toContainText('Alpha Node Target');
  await page
    .getByTestId('bulk-delete-sites-modal')
    .getByRole('button', { name: /Cancel|取消/ })
    .click();

  // Remove hidden selection leaves only visible item selected
  await page.getByTestId('sites-bulk-clear-hidden').click();
  await expect(page.getByTestId('sites-bulk-hidden-count')).toHaveCount(0);
  await expect(page.getByTestId('sites-bulk-toolbar')).toContainText('1');

  // Re-select both in Alpha, delete alphaNode directly via API to force a real 404 partial failure during bulk archive
  await page.getByTestId('sites-runtime-filter').selectOption('');
  await page.getByTestId(`site-select-${alphaNode}`).click();
  const delRes = await client.raw('DELETE', `/api/sites/${alphaNode}`);
  expect(delRes.ok).toBeTruthy();

  await page
    .getByTestId('sites-bulk-toolbar')
    .getByRole('button', { name: /Archive|归档/ })
    .click();
  await expect(page.getByTestId('sites-bulk-error-banner')).toBeVisible();
  await expect(page.getByTestId('sites-bulk-error-banner')).toContainText('Alpha Node Target');
  await expect(page.getByTestId('sites-filter-archived')).toContainText('1');
  await page.getByTestId('sites-filter-archived').click();
  await expect(page.getByTestId(`site-status-${alphaPhp}`)).toContainText(/Archived|已归档/);
});

test('LocalDataView cancels stale request-id debounce when filters change rapidly and matches exported audit records', async ({
  page,
}) => {
  await page.clock.install();
  await page.goto(baseURL);
  // Seed at least one admin allow activity entry via Settings -> Local Data so the audit table is populated independently of test order
  await page.getByTestId('nav-settings').click();
  await expect(page.getByTestId('settings-view')).toBeVisible();
  await page.getByTestId('settings-tab-workspace').click();
  await page.getByTestId('settings-export-db-btn').click();
  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('local-data-view')).toBeVisible();
  await expect(page.getByTestId('activity-table')).toBeVisible();

  // Type into debounced request-id input and immediately change actor filter before the 250ms timer fires
  const requestIdInput = page.getByTestId('activity-request-id-filter');
  await requestIdInput.fill('nonexistent-req-token-xyz');
  await page.getByTestId('activity-actor-admin').click();
  await requestIdInput.fill('');
  const filteredActivityPromise = page.waitForResponse((r) => {
    if (r.request().method() !== 'GET' || !r.url().includes('/api/activity')) return false;
    const params = new URL(r.url()).searchParams;
    return (
      params.get('actor') === 'admin' && params.get('decision') === 'allow' && !params.get('q')
    );
  });
  await page.getByTestId('activity-decision-allow').click();
  await filteredActivityPromise;

  // Advance virtual clock past the 250ms debounce window and confirm no stale debounced query fires afterwards
  const lateActivityQueries: string[] = [];
  const onLateActivityRequest = (req: { url: () => string; method: () => string }) => {
    if (req.method() !== 'GET' || !req.url().includes('/api/activity')) return;
    lateActivityQueries.push(req.url());
  };
  page.on('request', onLateActivityRequest);
  await page.clock.fastForward(400);
  page.off('request', onLateActivityRequest);
  expect(lateActivityQueries).toEqual([]);
  await expect(page.getByTestId('activity-table').locator('tbody tr')).not.toHaveCount(0);

  // Trigger audit JSON export and confirm downloaded payload matches the latest filtered query
  const exportRespPromise = page.waitForResponse(
    (r) => r.url().includes('/api/activity/export') && r.request().method() === 'GET'
  );
  const downloadPromise = page.waitForEvent('download');
  await page.getByTestId('activity-export-btn').click();
  await page.getByRole('menuitem', { name: /JSON/ }).click();
  const [exportResp, download] = await Promise.all([exportRespPromise, downloadPromise]);
  expect(exportResp.ok()).toBeTruthy();
  expect(download.suggestedFilename()).toMatch(/^noone-audit-.*\.json$/);
  const exportUrl = new URL(exportResp.url());
  expect(exportUrl.searchParams.get('actor')).toBe('admin');
  expect(exportUrl.searchParams.get('decision')).toBe('allow');
  expect(exportUrl.searchParams.get('q')).toBeNull();

  const exportedDoc = JSON.parse((await readDownloadBuffer(download)).toString('utf8')) as {
    exported_at: string;
    filters: Record<string, string>;
    total: number;
    exported_count: number;
    truncated: boolean;
    items: Array<{ actor_type: string; decision: string }>;
  };
  expect(exportedDoc.exported_at).toBeTruthy();
  expect(exportedDoc.exported_count).toBeGreaterThan(0);
  expect(exportedDoc.items.length).toBe(exportedDoc.exported_count);
  expect(exportedDoc.total).toBeGreaterThanOrEqual(exportedDoc.exported_count);
  expect(exportedDoc.truncated).toBe(false);
  expect(exportedDoc.filters.actor).toBe('admin');
  expect(exportedDoc.filters.decision).toBe('allow');
  expect(Number(exportResp.headers()['x-export-count'])).toBe(exportedDoc.exported_count);
  for (const row of exportedDoc.items) {
    expect(row.actor_type).toBe('admin');
    expect(row.decision).toBe('allow');
  }
});

test('MCP site plugin authorization displays endpoint URLs in table and dialogs to distinguish same-named sites', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);

  await page.goto(baseURL);
  const client = await createSessionClient(baseURL);

  const createSite = async (name: string, endpoint: string) => {
    const r = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name,
      runtime: 'php',
      endpoint,
    });
    expect(r.ok).toBeTruthy();
    return r.data.site.id;
  };

  const endpointA = 'https://edge-a.internal:8443/api/v1/health';
  const endpointB = 'https://edge-b.internal:9443/gateway/status';
  const siteA = await createSite('Duplicate Portal', endpointA);
  const siteB = await createSite('Duplicate Portal', endpointB);

  await page.reload();
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-site-perms-table')).toBeVisible();

  await expect(page.getByTestId(`mcp-site-endpoint-${siteA}`)).toHaveText(endpointA);
  await expect(page.getByTestId(`mcp-site-endpoint-${siteB}`)).toHaveText(endpointB);

  await page.getByTestId(`edit-mcp-site-perm-${siteA}`).click();
  await expect(page.getByTestId('mcp-site-perm-modal')).toBeVisible();
  await expect(page.getByTestId('mcp-site-perm-modal-endpoint')).toHaveText(endpointA);
  await page.getByTestId('mcp-scope-diag:read').check();
  await page.getByTestId('mcp-scope-cmd:exec').check();
  await expect(page.getByTestId('cmd-exec-risk-warning')).toBeVisible();
  await page.getByTestId('mcp-scope-plugin:manage').check();
  await expect(page.getByTestId('plugin-manage-risk-warning')).toBeVisible();
  await page.getByTestId('mcp-scope-file:read').check();
  await page.getByTestId('mcp-site-allowed-roots').fill('/var/www');
  await page.getByTestId('mcp-site-perm-submit').click();
  await expect(page.getByTestId(`mcp-site-scopes-${siteA}`)).toContainText('diag:read');
  await expect(page.getByTestId(`mcp-site-scopes-${siteA}`)).toContainText('cmd:exec');
  await expect(page.getByTestId(`mcp-site-scopes-${siteA}`)).toContainText('plugin:manage');
  await expect(page.getByTestId(`mcp-site-scopes-${siteA}`)).toContainText('file:read');

  const toolsCountText = (await page.getByTestId('mcp-tools-count').textContent()) ?? '';
  const toolsCountMatch = toolsCountText.match(/\d+/);
  expect(toolsCountMatch).not.toBeNull();
  expect(Number.parseInt(toolsCountMatch![0], 10)).toBeGreaterThanOrEqual(100);
  await page.getByTestId('mcp-tools-catalog-toggle').click();
  await expect(page.getByTestId('mcp-tools-group-diag:read')).toContainText('collect_snapshot');
  await expect(page.getByTestId('mcp-tools-group-port:scan')).toContainText('scan_risk_ports');
  await expect(page.getByTestId('mcp-tools-group-proc:read')).toContainText(
    'inspect_process_ports'
  );
  await expect(page.getByTestId('mcp-tools-group-http:send')).toContainText('send_http_request');
  await expect(page.getByTestId('mcp-tools-group-container:read')).toContainText(
    'list_java_components'
  );
  await expect(page.getByTestId('mcp-tools-group-cmd:exec')).toContainText('exec_command');
  await expect(page.getByTestId('mcp-tools-group-plugin:manage')).toContainText('list_plugins');

  await page.getByTestId(`revoke-mcp-site-perm-${siteA}`).click();
  await expect(page.getByTestId('mcp-revoke-site-perm-dialog')).toBeVisible();
  await expect(page.getByTestId('mcp-revoke-site-perm-endpoint')).toHaveText(endpointA);
  await page.getByTestId('mcp-confirm-revoke-site-perm-btn').click();
  await expect(page.getByTestId(`mcp-site-scopes-${siteA}`)).toContainText('Denied');

  expect(consoleErrors).toEqual([]);
});

test('MCP site plugin authorizations group tree, pagination, status pills, and search filters', async ({
  page,
}) => {
  const consoleErrors = attachConsoleErrorCollector(page);

  await page.goto(baseURL);
  const client = await createSessionClient(baseURL);

  const createGroup = async (name: string, parent_id?: string) => {
    const r = await client.json<{ group: { id: string } }>('POST', '/api/groups', {
      name,
      parent_id: parent_id ?? null,
    });
    expect(r.ok).toBeTruthy();
    return r.data.group.id;
  };

  const createSite = async (name: string, runtime: string, group_id: string, endpoint: string) => {
    const r = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name,
      runtime,
      group_id,
      endpoint,
    });
    expect(r.ok).toBeTruthy();
    return r.data.site.id;
  };

  const parentGroupId = await createGroup('MCP Tree Cluster');
  const childGroupId = await createGroup('MCP Tree Payment', parentGroupId);
  const emptyGroupId = await createGroup('MCP Tree Empty');

  const parentSiteId = await createSite(
    'Cluster Gateway Java',
    'java',
    parentGroupId,
    'https://cluster-gw.internal/noone.jsp'
  );
  const childAuthSiteId = await createSite(
    'Payment Worker Node',
    'nodejs',
    childGroupId,
    'https://pay-worker.internal/noone.js'
  );
  const childDeniedSiteId = await createSite(
    'Payment Shadow PHP',
    'php',
    childGroupId,
    'https://pay-shadow.internal/noone.php'
  );
  for (let i = 1; i <= 20; i += 1) {
    await createSite(
      `Payment Batch ${String(i).padStart(2, '0')}`,
      'java',
      childGroupId,
      `https://pay-batch-${i}.internal/noone.jsp`
    );
  }

  // Grant read-only scope to parent site and high-risk scope to child site
  const permParent = await client.json('PUT', `/api/mcp/permissions/${parentSiteId}`, {
    scopes: ['diag:read'],
    allowed_roots: [],
  });
  expect(permParent.ok).toBeTruthy();

  const permChild = await client.json('PUT', `/api/mcp/permissions/${childAuthSiteId}`, {
    scopes: ['file:read', 'cmd:exec'],
    allowed_roots: ['/srv/payment'],
  });
  expect(permChild.ok).toBeTruthy();

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.reload();
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('mcp-group-tree')).toBeVisible();
  await expect(page.getByTestId('mcp-group-all')).toHaveCount(0);
  await expect(page.getByTestId('mcp-site-perms-table')).toBeVisible();

  const assertEqualHeightPanes = async () => {
    const metrics = await page.evaluate(() => {
      const left = document
        .querySelector('[data-testid="mcp-auth-group-panel"]')
        ?.getBoundingClientRect();
      const right = document
        .querySelector('[data-testid="mcp-auth-table-pane"]')
        ?.getBoundingClientRect();
      if (!left || !right) return null;
      return {
        topDiff: Math.abs(left.top - right.top),
        bottomDiff: Math.abs(left.bottom - right.bottom),
        heightDiff: Math.abs(left.height - right.height),
      };
    });
    expect(metrics).not.toBeNull();
    expect(metrics!.topDiff).toBeLessThanOrEqual(1);
    expect(metrics!.bottomDiff).toBeLessThanOrEqual(1);
    expect(metrics!.heightDiff).toBeLessThanOrEqual(1);
  };

  await assertEqualHeightPanes();

  // Group tree aggregates subtree authorized/total counts (1 parent + 22 child = 23 total)
  await expect(page.getByTestId(`mcp-group-count-${parentGroupId}`)).toHaveText('2/23');
  await expect(page.getByTestId(`mcp-group-count-${childGroupId}`)).toHaveText('1/22');
  await expect(page.getByTestId(`mcp-group-count-${emptyGroupId}`)).toHaveText('0');

  // Selecting parent group scopes to parent + child subgroup with pagination (default 10 per page -> 3 pages)
  await page.getByTestId(`mcp-group-node-${parentGroupId}`).click();
  await expect(page.getByTestId('mcp-auth-page-info')).toHaveText(/1\s*(?:of|\/)\s*3.*23/);
  await expect(page.getByTestId('mcp-site-perms-table').locator('tbody tr')).toHaveCount(10);
  await expect(page.getByTestId('mcp-auth-prev-page')).toBeDisabled();
  await expect(page.getByTestId('mcp-auth-next-page')).toBeEnabled();
  await expect(page.getByTestId(`mcp-site-row-${parentSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-row-${childAuthSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-subgroup-chip-${childAuthSiteId}`)).toContainText(
    'MCP Tree Payment'
  );
  await assertEqualHeightPanes();

  // Navigate to page 2 and page 3 -> shows 10 rows then remaining 3 rows with equal pane height
  await page.getByTestId('mcp-auth-next-page').click();
  await expect(page.getByTestId('mcp-auth-page-info')).toHaveText(/2\s*(?:of|\/)\s*3.*23/);
  await expect(page.getByTestId('mcp-site-perms-table').locator('tbody tr')).toHaveCount(10);
  await expect(page.getByTestId('mcp-auth-prev-page')).toBeEnabled();
  await expect(page.getByTestId('mcp-auth-next-page')).toBeEnabled();

  await page.getByTestId('mcp-auth-next-page').click();
  await expect(page.getByTestId('mcp-auth-page-info')).toHaveText(/3\s*(?:of|\/)\s*3.*23/);
  await expect(page.getByTestId('mcp-site-perms-table').locator('tbody tr')).toHaveCount(3);
  await expect(page.getByTestId('mcp-auth-next-page')).toBeDisabled();
  await expect(page.getByTestId('mcp-auth-prev-page')).toBeEnabled();
  await assertEqualHeightPanes();

  // Increase page size to 50 -> resets to page 1 of 1 with all 23 rows visible
  await page.getByTestId('mcp-auth-pagesize-select').selectOption('50');
  await expect(page.getByTestId('mcp-auth-page-info')).toHaveText(/1\s*(?:of|\/)\s*1.*23/);
  await expect(page.getByTestId('mcp-site-perms-table').locator('tbody tr')).toHaveCount(23);
  await page.getByTestId('mcp-auth-pagesize-select').selectOption('10');

  // Status pills filter within the selected group subtree
  await page.getByTestId('mcp-auth-filter-high_risk').click();
  await expect(page.getByTestId(`mcp-site-row-${childAuthSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-row-${parentSiteId}`)).toHaveCount(0);
  await expect(page.getByTestId(`mcp-site-row-${childDeniedSiteId}`)).toHaveCount(0);

  await page.getByTestId('mcp-auth-filter-denied').click();
  await expect(page.getByTestId(`mcp-site-row-${childDeniedSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-row-${childAuthSiteId}`)).toHaveCount(0);

  await page.getByTestId('mcp-auth-filter-all').click();

  // Search matches allowed root path and resets cleanly
  await page.getByTestId('mcp-auth-search-input').fill('/srv/payment');
  await expect(page.getByTestId(`mcp-site-row-${childAuthSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-row-${parentSiteId}`)).toHaveCount(0);
  await page.getByTestId('mcp-auth-reset-filters-btn').click();
  await expect(page.getByTestId(`mcp-site-row-${parentSiteId}`)).toBeVisible();

  // Clicking subgroup chip drills into child group and shows parent > child breadcrumb
  await page.getByTestId(`mcp-site-subgroup-chip-${childAuthSiteId}`).click();
  await expect(page.getByTestId('mcp-auth-group-breadcrumb')).toContainText('MCP Tree Cluster');
  await expect(page.getByTestId('mcp-auth-group-breadcrumb')).toContainText('MCP Tree Payment');
  await expect(page.getByTestId(`mcp-site-row-${childAuthSiteId}`)).toBeVisible();
  await expect(page.getByTestId(`mcp-site-row-${parentSiteId}`)).toHaveCount(0);
  await expect(page.getByTestId('mcp-auth-page-info')).toHaveText(/1\s*(?:of|\/)\s*3.*22/);

  // Selecting empty group shows group-scoped empty state with aligned pane heights
  await page.getByTestId(`mcp-group-node-${emptyGroupId}`).click();
  await expect(page.getByTestId('mcp-empty-group-sites')).toBeVisible();
  await assertEqualHeightPanes();
  await page.getByTestId(`mcp-group-node-${parentGroupId}`).click();
  await expect(page.getByTestId('mcp-site-perms-table')).toBeVisible();

  // Expand tools catalog and verify live search filtering
  await page.getByTestId('mcp-tools-catalog-toggle').click();
  await expect(page.getByTestId('mcp-tools-catalog')).toBeVisible();
  await page.getByTestId('mcp-tools-search-input').fill('exec_command');
  await expect(page.getByTestId('mcp-tools-group-cmd:exec')).toBeVisible();
  await expect(page.getByTestId('mcp-tools-group-diag:read')).toHaveCount(0);
  await page.getByTestId('mcp-tools-search-clear-btn').click();
  await expect(page.getByTestId('mcp-tools-group-diag:read')).toBeVisible();

  expect(consoleErrors).toEqual([]);
});
