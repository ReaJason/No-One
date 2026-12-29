import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { readDownloadBuffer } from './helpers/downloads';
import { startInProcessNodeTarget, type InProcessNodeTarget } from './helpers/nodeMiddleware';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let baseURL = '';
let sandboxDir = '';
let primaryDbPath = '';
let secondDbPath = '';
let nodeTarget: InProcessNodeTarget | null = null;

function seedSqliteDatabase(dbPath: string, sql: string): void {
  execFileSync('sqlite3', [dbPath], {
    input: sql,
    stdio: ['pipe', 'pipe', 'pipe'],
  });
}

async function stopTargetServer(): Promise<void> {
  if (!nodeTarget) return;
  const current = nodeTarget;
  nodeTarget = null;
  await current.stop();
}

async function assertNoHorizontalOverflow(page: Page): Promise<void> {
  const metrics = await page.evaluate(() => ({
    docOverflow: document.documentElement.scrollWidth - window.innerWidth,
    bodyOverflow: document.body.scrollWidth - window.innerWidth,
  }));
  expect(metrics.docOverflow).toBeLessThanOrEqual(1);
  expect(metrics.bodyOverflow).toBeLessThanOrEqual(1);
}

test.beforeAll(async () => {
  // Verify sqlite3 CLI is available for Node.js db.manager SQLite backend
  execFileSync('sqlite3', ['--version'], { stdio: 'pipe' });

  sandboxDir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-db-sandbox-')));
  primaryDbPath = path.join(sandboxDir, 'lab_primary.sqlite');
  secondDbPath = path.join(sandboxDir, 'linked_audit.sqlite');

  seedSqliteDatabase(
    primaryDbPath,
    `
CREATE TABLE users (
  id INTEGER PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  note TEXT,
  meta TEXT,
  payload BLOB
);
CREATE INDEX idx_users_note ON users(note);
INSERT INTO users (id, email, note, meta, payload) VALUES
  (1, 'alice@example.com', 'NULL', '{"role":"admin","flags":["db","ops"],"level":9}', X'DEADBEEF01020304CAFEBABE'),
  (2, 'bob@example.com', NULL, '{"role":"analyst","active":true}', X'0011223344556677'),
  (3, 'carol@example.com', 'operator', '{"role":"viewer","team":"blue"}', NULL);

CREATE TABLE products (
  id INTEGER PRIMARY KEY,
  sku TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  price REAL NOT NULL
);
INSERT INTO products (id, sku, title, price) VALUES
  (1, 'SKU-001', 'Alpha Sensor', 19.5),
  (2, 'SKU-002', 'Beta Relay', 42.0);

CREATE VIEW active_users_view AS
  SELECT id, email, note FROM users WHERE note IS NOT NULL;
`
  );

  seedSqliteDatabase(
    secondDbPath,
    `
CREATE TABLE audit_events (
  id INTEGER PRIMARY KEY,
  event TEXT NOT NULL
);
INSERT INTO audit_events (id, event) VALUES (1, 'linked_from_fm');
`
  );

  nodeTarget = await startInProcessNodeTarget();

  server = await startHeadlessServer('noone-e2e-db-ws-');
  baseURL = server.baseURL;
});

test.afterAll(async () => {
  await stopTargetServer();
  await server?.stop();
  server = null;
  if (sandboxDir) {
    fs.rmSync(sandboxDir, { recursive: true, force: true });
  }
});

test('Database Workbench E2E: connection wizard, catalog tabs, filtering, staged mutate, SQL console, exports, inspector, FileManager link, i18n & cached replay', async ({
  page,
  context,
}) => {
  test.slow();
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  let expectedConflict409 = false;
  let expectedOfflineConnectFailure = false;

  const attachErrorListeners = (targetPage: Page) => {
    targetPage.on('pageerror', (err) => pageErrors.push(err.message));
    targetPage.on('console', (msg) => {
      if (msg.type() !== 'error') return;
      const text = msg.text();
      if (expectedConflict409 && /status of 409\b/i.test(text)) {
        return;
      }
      if (expectedOfflineConnectFailure && /status of (502|503|504)\b/i.test(text)) {
        return;
      }
      consoleErrors.push(text);
    });
  };
  attachErrorListeners(page);

  await page.goto(baseURL);

  // Pair a real loopback Node.js connector site
  await openGenerator(page);
  await selectWizardRuntime(page, 'nodejs');
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewPromise;
  expect(previewResp.ok()).toBeTruthy();
  const scriptContent: string = (await previewResp.json()).script.content;
  nodeTarget!.setMiddlewareFromCode(scriptContent, 'noone-db-middleware.js');

  await page.getByTestId('generator-pair-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await page.getByTestId('create-site-name').fill('DB Local Node');
  await page.getByTestId('create-site-endpoint').fill(nodeTarget!.url);
  const createSitePromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
  );
  await page.getByTestId('create-site-submit').click();
  const siteId: string = (await (await createSitePromise).json()).site.id;
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Verify direct /?site=<id>&tab=database route canonicalizes to /sites/<id>?tab=database
  await page.goto(`${baseURL}/?site=${siteId}&tab=database`);
  await expect(page).toHaveURL(new RegExp(`/sites/${siteId}\\?tab=database$`));
  await expect(page.getByTestId('database-view')).toBeVisible({ timeout: 20_000 });

  // 1. Open site workbench -> verify Database is in Core sidebar with shortcut 4 -> open via keyboard shortcut -> discover dialog + URI paste parse + plaintext password + SQLite test & save
  await page.goto(`${baseURL}/sites/${siteId}`);
  await expect(page.getByTestId('snapshot-detail-panel')).toBeVisible({ timeout: 20_000 });
  const coreGroup = page.getByTestId('site-nav-group-core');
  const dbNavBtn = coreGroup.getByTestId('site-nav-database');
  await expect(dbNavBtn).toBeVisible();
  await expect(dbNavBtn).toHaveAttribute('aria-keyshortcuts', /(Meta|Control)\+4/);
  const dbShortcut = (await dbNavBtn.getAttribute('aria-keyshortcuts')) ?? 'Control+4';
  await page.keyboard.press(dbShortcut);
  await expect(page.getByTestId('database-view')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('db-no-connections-empty')).toBeVisible();
  await expect(page.getByTestId('db-empty-discover-btn')).toBeVisible();
  await expect(page.getByTestId('db-toolbar-discover-btn')).toBeVisible();

  // Open Site Database Discovery dialog from empty state -> auto-scan & Re-scan
  const emptyInspectPromise = page.waitForResponse(
    (r) => r.url().endsWith('/database/inspect-site') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-empty-discover-btn').click();
  await expect(page.getByTestId('db-site-inspector-dialog')).toBeVisible();
  const emptyInspectResp = await emptyInspectPromise;
  expect(emptyInspectResp.ok()).toBeTruthy();
  await expect(
    page.getByTestId('db-inspector-groups').or(page.getByTestId('db-inspector-empty'))
  ).toBeVisible({ timeout: 15_000 });

  const rescanPromise = page.waitForResponse(
    (r) => r.url().endsWith('/database/inspect-site') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-inspector-rescan-btn').click();
  expect((await rescanPromise).ok()).toBeTruthy();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('db-site-inspector-dialog')).toHaveCount(0);

  await page.getByTestId('db-empty-new-conn-btn').click();
  await expect(page.getByTestId('db-connection-dialog')).toBeVisible();
  await expect(page.getByTestId('db-conn-auto-discover-btn')).toBeVisible();

  // Paste generic H2 JDBC URL and verify generic engine + plaintext password + preserved url_override
  await page
    .getByTestId('db-conn-paste-input')
    .fill('jdbc:h2:mem:labdb;USER=sa;PASSWORD=h2PlainSecret!');
  await page.getByTestId('db-conn-parse-btn').click();
  await expect(page.getByTestId('db-conn-engine-select')).toHaveValue('generic');
  await expect(page.getByTestId('db-conn-username-input')).toHaveValue('sa');
  await expect(page.getByTestId('db-conn-password-input')).toHaveAttribute('type', 'text');
  await expect(page.getByTestId('db-conn-password-input')).toHaveValue('h2PlainSecret!');

  // Paste JDBC connection string, verify auto-parse and full-visibility plaintext password input
  await page
    .getByTestId('db-conn-paste-input')
    .fill('jdbc:postgresql://alice:s3cr3tPlain!@10.20.30.40:5433/appdb');
  await page.getByTestId('db-conn-parse-btn').click();

  await expect(page.getByTestId('db-conn-engine-select')).toHaveValue('postgresql');
  await expect(page.getByTestId('db-conn-host-input')).toHaveValue('10.20.30.40');
  await expect(page.getByTestId('db-conn-port-input')).toHaveValue('5433');
  await expect(page.getByTestId('db-conn-database-input')).toHaveValue('appdb');
  await expect(page.getByTestId('db-conn-username-input')).toHaveValue('alice');
  await expect(page.getByTestId('db-conn-password-input')).toHaveAttribute('type', 'text');
  await expect(page.getByTestId('db-conn-password-input')).toHaveValue('s3cr3tPlain!');

  // Configure SQLite connection, click Test Connection -> verify success -> Save
  await page.getByTestId('db-conn-engine-select').selectOption('sqlite');
  await page.getByTestId('db-conn-name-input').fill('Primary Lab SQLite');
  await page.getByTestId('db-conn-sqlite-path-input').fill(primaryDbPath);

  const testConnRespPromise = page.waitForResponse(
    (r) =>
      r.url().includes('/database/connections/') &&
      r.url().endsWith('/test') &&
      r.request().method() === 'POST'
  );
  await page.getByTestId('db-conn-test-btn').click();
  const testConnResp = await testConnRespPromise;
  expect(testConnResp.ok()).toBeTruthy();
  await expect(page.getByTestId('db-conn-test-success')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('db-conn-save-btn').click();
  await expect(page.getByTestId('db-connection-dialog')).toHaveCount(0);
  await expect(page.getByTestId('db-connection-switcher')).toContainText('Primary Lab SQLite', {
    timeout: 15_000,
  });

  // Verify toolbar Discover Site Databases button opens discovery dialog with existing connections
  const toolbarInspectPromise = page.waitForResponse(
    (r) => r.url().endsWith('/database/inspect-site') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-toolbar-discover-btn').click();
  await expect(page.getByTestId('db-site-inspector-dialog')).toBeVisible();
  expect((await toolbarInspectPromise).ok()).toBeTruthy();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('db-site-inspector-dialog')).toHaveCount(0);

  // 2. Context Bar DB selector, Sidebar Tables/Views groups & filter, Preview/Pin tabs & Ctrl+P Quick Jump
  const dbSelect = page.getByTestId('db-database-select');
  await expect(dbSelect).toBeVisible({ timeout: 15_000 });
  await expect(dbSelect).toHaveValue('main');

  await expect(page.getByTestId('db-sidebar-group-tables')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('db-sidebar-object-users')).toBeVisible();
  await expect(page.getByTestId('db-sidebar-object-products')).toBeVisible();
  await expect(page.getByTestId('db-sidebar-group-views')).toBeVisible();
  await expect(page.getByTestId('db-sidebar-object-active_users_view')).toBeVisible();

  await page.getByTestId('db-sidebar-filter-input').fill('prod');
  await expect(page.getByTestId('db-sidebar-object-products')).toBeVisible();
  await expect(page.getByTestId('db-sidebar-object-users')).toHaveCount(0);
  await page.getByTestId('db-sidebar-filter-input').fill('');
  await expect(page.getByTestId('db-sidebar-object-users')).toBeVisible();

  const workspaceTabs = page.locator('[data-testid^="db-workspace-tab-"]');
  // Single-click users -> opens italic preview tab
  await page.getByTestId('db-sidebar-object-users').click();
  await expect(page.getByTestId('db-table-tab-users')).toBeVisible({ timeout: 15_000 });
  await expect(workspaceTabs).toHaveCount(1);
  await expect(workspaceTabs.first().locator('span.font-mono')).toHaveClass(/italic/);

  // Single-click products -> replaces preview tab in place
  await page.getByTestId('db-sidebar-object-products').click();
  await expect(page.getByTestId('db-table-tab-products')).toBeVisible({ timeout: 15_000 });
  await expect(workspaceTabs).toHaveCount(1);
  await expect(workspaceTabs.first()).toContainText('products');
  await expect(workspaceTabs.first().locator('span.font-mono')).toHaveClass(/italic/);

  // Double-click products in sidebar -> pins tab (italic removed)
  await page.getByTestId('db-sidebar-object-products').dblclick();
  await expect(workspaceTabs.first().locator('span.font-mono')).not.toHaveClass(/italic/);

  // Single-click users -> opens as second tab without replacing pinned products tab
  await page.getByTestId('db-sidebar-object-users').click();
  await expect(page.getByTestId('db-table-tab-users')).toBeVisible({ timeout: 15_000 });
  await expect(workspaceTabs).toHaveCount(2);

  // Ctrl+P Quick Jump -> jump to active_users_view
  await page.keyboard.press('Control+p');
  await expect(page.getByTestId('db-quick-jump-dialog')).toBeVisible();
  await page.getByTestId('db-quick-jump-input').fill('active_users_view');
  await expect(page.getByTestId('db-quick-jump-item-0')).toContainText('active_users_view');
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('db-quick-jump-dialog')).toHaveCount(0);
  await expect(page.getByTestId('db-table-tab-active_users_view')).toBeVisible({ timeout: 15_000 });

  // Double-click users in sidebar to activate & pin it for filtering/editing
  await page.getByTestId('db-sidebar-object-users').dblclick();
  await expect(page.getByTestId('db-table-tab-users')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('db-grid-row-2')).toBeVisible({ timeout: 15_000 });

  // 3. Filter Bar capsules (IS NULL and =) + Data / Structure / DDL subviews
  await page.getByTestId('db-filter-add-btn').click();
  const filterForm = page.getByTestId('db-filter-add-form');
  await expect(filterForm).toBeVisible();
  await filterForm.locator('select').nth(0).selectOption('note');
  await filterForm.locator('select').nth(1).selectOption('IS NULL');
  await page.getByTestId('db-filter-confirm-add-btn').click();
  await expect(page.getByTestId('db-filter-pill-note')).toContainText('IS NULL');

  await page.getByTestId('db-filter-apply-btn').click();
  await expect(page.getByTestId('db-grid-row-0')).toContainText('bob@example.com');
  await expect(page.getByTestId('db-grid-row-1')).toHaveCount(0);

  // Remove IS NULL pill and add email = alice@example.com
  await page.getByTestId('db-filter-pill-note').locator('button').click();
  await expect(page.getByTestId('db-filter-pill-note')).toHaveCount(0);
  await page.getByTestId('db-filter-add-btn').click();
  await filterForm.locator('select').nth(0).selectOption('email');
  await filterForm.locator('select').nth(1).selectOption('=');
  await page.getByTestId('db-filter-value-input').fill('alice@example.com');
  await page.getByTestId('db-filter-confirm-add-btn').click();
  await expect(page.getByTestId('db-filter-pill-email')).toContainText('alice@example.com');

  await page.getByTestId('db-filter-apply-btn').click();
  await expect(page.getByTestId('db-grid-row-0')).toContainText('alice@example.com');
  await expect(page.getByTestId('db-grid-row-1')).toHaveCount(0);

  // Clear filter and reload all 3 rows
  await page.getByTestId('db-filter-pill-email').locator('button').click();
  await page.getByTestId('db-table-refresh-btn').click();
  await expect(page.getByTestId('db-grid-row-2')).toBeVisible({ timeout: 15_000 });

  // Switch Data -> Structure -> DDL -> Data
  await page.getByTestId('db-table-subview-structure').click();
  await expect(page.getByTestId('db-structure-view')).toBeVisible();
  await expect(page.getByTestId('db-structure-columns-table')).toContainText('email');
  await expect(page.getByTestId('db-structure-columns-table')).toContainText('payload');
  await expect(page.getByTestId('db-structure-indexes-table')).toContainText('idx_users_note');

  await page.getByTestId('db-table-subview-ddl').click();
  await expect(page.getByTestId('db-ddl-view')).toBeVisible();
  await expect(page.getByTestId('db-ddl-view')).toContainText('CREATE TABLE');
  await expect(page.getByTestId('db-ddl-view')).toContainText('users');

  await page.getByTestId('db-table-subview-data').click();
  await expect(page.getByTestId('db-data-grid')).toBeVisible();
  await expect(page.getByTestId('db-table-add-row-btn')).toBeVisible({ timeout: 15_000 });

  // 4. Inline cell edit + Staged Changes SQL preview + UNIQUE conflict highlight preserving draft + fix & Ctrl+S atomic /mutate
  const bobEmailCell = page.getByTestId('db-grid-cell-1-email');
  await expect(bobEmailCell).toContainText('bob@example.com');
  await bobEmailCell.dblclick();
  await expect(page.getByTestId('db-grid-cell-editor')).toBeVisible();
  await page.getByTestId('db-grid-cell-editor').fill('alice@example.com');
  await page.getByTestId('db-grid-cell-editor').press('Enter');

  await expect(page.getByTestId('db-staged-changes-bar')).toBeVisible();
  await page.getByTestId('db-staged-preview-sql-btn').click();
  await expect(page.getByTestId('db-staged-sql-preview-dialog')).toBeVisible();
  await expect(page.getByTestId('db-staged-sql-preview-dialog')).toContainText('UPDATE');
  await expect(page.getByTestId('db-staged-sql-preview-dialog')).toContainText('alice@example.com');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('db-staged-sql-preview-dialog')).toHaveCount(0);

  // Verify Control+s inside an editable input does NOT commit staged mutations, and Discard All requires AlertDialog confirmation
  await page.getByTestId('db-sidebar-filter-input').click();
  await page.keyboard.press('Control+s');
  await expect(page.getByTestId('db-staged-changes-bar')).toBeVisible();

  await page.getByTestId('db-staged-discard-btn').click();
  await expect(page.getByTestId('db-staged-discard-dialog')).toBeVisible();
  await page.getByTestId('db-staged-discard-confirm-btn').click();
  await expect(page.getByTestId('db-staged-changes-bar')).toHaveCount(0);

  // Re-stage duplicate email edit to trigger UNIQUE constraint violation -> row highlighted & draft preserved
  await bobEmailCell.dblclick();
  await expect(page.getByTestId('db-grid-cell-editor')).toBeVisible();
  await page.getByTestId('db-grid-cell-editor').fill('alice@example.com');
  await page.getByTestId('db-grid-cell-editor').press('Enter');
  await expect(page.getByTestId('db-staged-changes-bar')).toBeVisible();

  // Trigger UNIQUE constraint violation -> row highlighted & draft preserved
  expectedConflict409 = true;
  const conflictMutatePromise = page.waitForResponse(
    (r) => r.url().endsWith('/mutate') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-staged-commit-btn').click();
  await conflictMutatePromise;

  await expect(page.getByTestId('db-staged-changes-bar')).toBeVisible();
  await expect(page.getByTestId('db-grid-row-1')).toHaveClass(/ring-destructive/);
  await expect(bobEmailCell).toContainText('alice@example.com');

  // Fix duplicate email and commit via Ctrl+S shortcut
  await bobEmailCell.dblclick();
  await expect(page.getByTestId('db-grid-cell-editor')).toBeVisible();
  await page.getByTestId('db-grid-cell-editor').fill('bob.updated@example.com');
  await page.getByTestId('db-grid-cell-editor').press('Enter');

  const commitMutatePromise = page.waitForResponse(
    (r) => r.url().endsWith('/mutate') && r.request().method() === 'POST'
  );
  await page.keyboard.press('Control+s');
  const commitMutateResp = await commitMutatePromise;
  expect(commitMutateResp.ok()).toBeTruthy();

  await expect(page.getByTestId('db-staged-changes-bar')).toHaveCount(0);
  await expect(bobEmailCell).toContainText('bob.updated@example.com');

  // Refresh from SQLite to confirm persistence
  const refreshQueryPromise = page.waitForResponse(
    (r) => r.url().endsWith('/query') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-table-refresh-btn').click();
  expect((await refreshQueryPromise).ok()).toBeTruthy();
  await expect(bobEmailCell).toContainText('bob.updated@example.com');

  // 5. SQL Console: multi-statement execution, NULL badge vs literal "NULL", save query, history & replay
  await page.getByTestId('db-new-query-tab-btn').click();
  await expect(page.getByTestId('db-query-tab')).toBeVisible();

  const multiSql =
    "UPDATE products SET price = 21.5 WHERE sku = 'SKU-001';\nUPDATE products SET price = 45.0 WHERE sku = 'SKU-002';";
  await page.getByTestId('db-sql-textarea').fill(multiSql);
  await expect(page.getByTestId('db-query-run-all-btn')).toBeVisible();
  await page.getByTestId('db-query-run-all-btn').click();

  await expect(page.getByTestId('db-query-result-tabs')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('db-query-result-tab-0')).toContainText('(1)');
  await expect(page.getByTestId('db-query-result-tab-1')).toContainText('(1)');
  await expect(page.getByTestId('db-query-update-result')).toContainText('1');
  await page.getByTestId('db-query-result-tab-1').click();
  await expect(page.getByTestId('db-query-update-result')).toContainText('1');

  // Run SELECT query to verify NULL badge vs literal "NULL" text and populate cached history preview
  const selectUsersSql = 'SELECT id, email, note FROM users ORDER BY id';
  await page.getByTestId('db-sql-textarea').fill(selectUsersSql);
  await page.getByTestId('db-query-run-btn').click();

  // Distinguish literal string "NULL" (row 0) vs SQL NULL badge (row 1)
  const literalNullCell = page.getByTestId('db-grid-cell-0-note');
  await expect(literalNullCell.locator('[data-cell-kind="text"]')).toHaveText('NULL', {
    timeout: 15_000,
  });
  await expect(literalNullCell.locator('[data-cell-kind="null"]')).toHaveCount(0);

  const sqlNullCell = page.getByTestId('db-grid-cell-1-note');
  await expect(sqlNullCell.locator('[data-cell-kind="null"]')).toHaveText('NULL');

  // Save query
  await page.getByTestId('db-query-save-btn').click();
  await expect(page.getByTestId('db-save-query-dialog')).toBeVisible();
  await page.getByTestId('db-save-query-name-input').fill('Users & NULL Check');
  await page.getByTestId('db-save-query-submit-btn').click();
  await expect(page.getByTestId('db-save-query-dialog')).toHaveCount(0);

  // Switch sidebar to Queries -> verify saved query & history list + click history entry to replay
  await page.getByTestId('db-sidebar-tab-queries').click();
  await expect(page.getByTestId('db-saved-queries-section')).toContainText('Users & NULL Check');
  const usersHistoryEntry = page
    .locator('[data-testid^="db-history-entry-"]')
    .filter({ hasText: 'SELECT id, email, note FROM users' })
    .first();
  await expect(usersHistoryEntry).toBeVisible({ timeout: 15_000 });
  await usersHistoryEntry.click();
  await expect(page.getByTestId('db-sql-textarea')).toHaveValue(selectUsersSql);

  // Switch sidebar back to Objects and open users table tab
  await page.getByTestId('db-sidebar-tab-objects').click();
  await page.getByTestId('db-sidebar-object-users').click();
  await expect(page.getByTestId('db-table-tab-users')).toBeVisible();

  // 6. Background non-blocking CSV / JSON / SQL export tasks -> succeeded, download & delete
  await page.getByTestId('db-table-export-btn').click();
  await expect(page.getByTestId('db-export-panel')).toBeVisible();

  const startAndWaitExport = async (format: 'csv' | 'json' | 'sql'): Promise<string> => {
    await page.getByTestId('db-export-format-select').selectOption(format);
    const startRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/database/exports') && r.request().method() === 'POST'
    );
    await page.getByTestId('db-export-start-btn').click();
    const startResp = await startRespPromise;
    expect(startResp.ok()).toBeTruthy();
    const jobId: string = (await startResp.json()).job.id;
    await expect(page.getByTestId(`db-export-job-${jobId}`)).toContainText('succeeded', {
      timeout: 15_000,
    });
    return jobId;
  };

  const csvJobId = await startAndWaitExport('csv');
  const jsonJobId = await startAndWaitExport('json');
  const sqlJobId = await startAndWaitExport('sql');

  // Verify CSV artifact download returns 200 with persisted row content
  const downloadPromise = page.waitForEvent('download');
  const artifactRespPromise = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/database/exports/${csvJobId}/artifact`) && r.request().method() === 'GET'
  );
  await page.getByTestId(`db-export-download-${csvJobId}`).click();
  const [download, artifactResp] = await Promise.all([downloadPromise, artifactRespPromise]);
  expect(artifactResp.ok()).toBeTruthy();
  const csvContent = (await readDownloadBuffer(download)).toString('utf8');
  expect(csvContent).toContain('bob.updated@example.com');

  // Verify deleting the SQL export job removes it from the list
  await page.getByTestId(`db-export-delete-${sqlJobId}`).click();
  await expect(page.getByTestId(`db-export-job-${sqlJobId}`)).toHaveCount(0);
  await expect(page.getByTestId(`db-export-job-${jsonJobId}`)).toBeVisible();

  // Close export popover
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('db-export-panel')).toHaveCount(0);

  // 7. Right Inspector Pane: Record view, JSON tree & Binary Hex preview, Diagnostics driver check
  await page.getByTestId('db-grid-cell-0-meta').click();
  await expect(page.getByTestId('db-inspector-pane')).toBeVisible();
  await expect(page.getByTestId('db-inspector-record-view')).toBeVisible();
  await expect(page.getByTestId('db-inspector-record-view')).toContainText('email');
  await expect(page.getByTestId('db-inspector-record-view')).toContainText('meta');

  await page.getByTestId('db-inspector-field-filter').fill('email');
  await expect(page.getByTestId('db-inspector-record-view')).toContainText('email');
  await page.getByTestId('db-inspector-field-filter').fill('');

  // Payload JSON tree
  await page.getByTestId('db-inspector-tab-payload').click();
  await expect(page.getByTestId('db-inspector-payload-view')).toBeVisible();
  await expect(page.getByTestId('db-inspector-payload-view')).toContainText('admin');
  await expect(page.getByTestId('db-inspector-payload-view')).toContainText('ops');

  // Payload Binary Hex preview
  await page.getByTestId('db-grid-cell-0-payload').click();
  await expect(page.getByTestId('db-inspector-payload-view')).toContainText(/de ad be ef/i);

  // Diagnostics driver inspection
  const inspectDriversPromise = page.waitForResponse(
    (r) => r.url().endsWith('/database/drivers/inspect') && r.request().method() === 'POST'
  );
  await page.getByTestId('db-open-diagnostics-btn').click();
  expect((await inspectDriversPromise).ok()).toBeTruthy();
  await expect(page.getByTestId('db-inspector-diagnostics-view')).toBeVisible();
  await expect(page.getByTestId('db-inspector-diagnostics-view')).toContainText('sqlite3');

  // 8. FileManager cross-tool linkage: open .sqlite file in Database Workbench
  // Switch to a query tab before switching connections via FileManager so previous table tab doesn't query the new DB
  await page.locator('[data-testid^="db-workspace-tab-qry-"]').first().click();
  await page.getByTestId('site-nav-files').click();
  await expect(page.getByTestId('file-manager-view')).toBeVisible({ timeout: 15_000 });
  await page.getByTestId('fs-path-input').fill(sandboxDir);
  await page.getByTestId('fs-go-btn').click();
  await expect(page.getByTestId('fs-entry-linked_audit.sqlite')).toBeVisible({ timeout: 15_000 });
  await page.getByTestId('fs-more-linked_audit.sqlite').click();
  await page.getByTestId('fs-open-db-linked_audit.sqlite').click();

  await expect(page.getByTestId('database-view')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('db-connection-dialog')).toBeVisible();
  await expect(page.getByTestId('db-conn-engine-select')).toHaveValue('sqlite');
  await expect(page.getByTestId('db-conn-sqlite-path-input')).toHaveValue(secondDbPath);
  await page.getByTestId('db-conn-save-btn').click();
  await expect(page.getByTestId('db-connection-dialog')).toHaveCount(0);
  await expect(page.getByTestId('db-sidebar-object-audit_events')).toBeVisible({ timeout: 15_000 });

  // Verify Delete Connection requires AlertDialog confirmation (clean up linked_audit connection)
  await page.getByTestId('db-connection-switcher').click();
  await expect(page.getByTestId('db-connection-menu')).toBeVisible();
  await page
    .locator('[data-testid^="db-connection-option-"]')
    .filter({ hasText: 'linked_audit' })
    .locator('[data-testid^="db-edit-connection-"]')
    .click();
  await expect(page.getByTestId('db-connection-dialog')).toBeVisible();
  await page.getByTestId('db-conn-delete-btn').click();
  await expect(page.getByTestId('db-conn-delete-dialog')).toBeVisible();
  await page.getByTestId('db-conn-delete-confirm-btn').click();
  await expect(page.getByTestId('db-connection-dialog')).toHaveCount(0);
  await expect(page.getByTestId('db-connection-switcher')).toContainText('Primary Lab SQLite', {
    timeout: 15_000,
  });

  // 9. Zero horizontal overflow + bilingual i18n toggle + offline cachedMode read-only replay
  await assertNoHorizontalOverflow(page);

  const settingsPage = await context.newPage();
  attachErrorListeners(settingsPage);
  await settingsPage.goto(baseURL);
  await settingsPage.getByTestId('nav-settings').click();
  await expect(settingsPage.getByTestId('locale-switcher')).toBeVisible();
  await settingsPage.getByTestId('locale-option-zh').click();
  await expect(settingsPage.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'zh');

  await expect(page.getByTestId('db-sidebar-tab-objects')).toContainText('对象');
  await expect(page.getByTestId('db-sidebar-tab-queries')).toContainText('查询簿');
  await assertNoHorizontalOverflow(page);

  await settingsPage.getByTestId('locale-option-en').click();
  await expect(settingsPage.getByTestId('locale-switcher')).toHaveAttribute('data-locale', 'en');
  await settingsPage.close();
  await expect(page.getByTestId('db-sidebar-tab-objects')).toContainText('Objects');

  // Stop connector server and verify offline cachedMode read-only replay on fresh page
  await stopTargetServer();

  const offlinePage = await context.newPage();
  expectedOfflineConnectFailure = true;
  attachErrorListeners(offlinePage);
  await offlinePage.goto(baseURL);
  await offlinePage.evaluate(() => localStorage.clear());

  await offlinePage.goto(`${baseURL}/sites/${siteId}`);
  await expect(offlinePage.getByTestId('site-connect-failed')).toBeVisible({ timeout: 20_000 });
  await offlinePage.getByTestId('enter-cached-mode-btn').click();
  await expect(offlinePage.getByTestId('cached-mode-banner')).toBeVisible();

  await expect(offlinePage.getByTestId('site-nav-database-cache-count')).toBeVisible();
  await offlinePage.getByTestId('site-nav-database').click();
  await expect(offlinePage.getByTestId('database-view')).toBeVisible({ timeout: 15_000 });
  await expect(offlinePage.getByTestId('db-refresh-catalog-btn')).toBeDisabled();
  await expect(offlinePage.getByTestId('db-toolbar-discover-btn')).toBeDisabled();

  await offlinePage.getByTestId('db-sidebar-tab-queries').click();
  await expect(offlinePage.getByTestId('db-saved-queries-section')).toContainText(
    'Users & NULL Check'
  );
  const offlineUsersHistory = offlinePage
    .locator('[data-testid^="db-history-entry-"]')
    .filter({ hasText: 'SELECT id, email, note FROM users' })
    .first();
  await expect(offlineUsersHistory).toBeVisible({ timeout: 15_000 });
  await offlineUsersHistory.click();

  await expect(offlinePage.getByTestId('db-query-tab')).toBeVisible();
  await expect(offlinePage.getByTestId('db-query-run-btn')).toBeDisabled();
  await expect(offlinePage.getByTestId('db-data-grid')).toContainText('bob.updated@example.com');
  await assertNoHorizontalOverflow(offlinePage);
  await offlinePage.close();

  expect(consoleErrors).toEqual([]);
  expect(pageErrors).toEqual([]);
});

test('Database regressions: Node 22 node:sqlite :memory:, local SQL import, export guard, and clean last-connection deletion', async ({
  page,
}) => {
  test.slow();
  const localTarget = await startInProcessNodeTarget();
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    await page.goto(baseURL);
    await openGenerator(page);
    await selectWizardRuntime(page, 'nodejs');
    const previewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const previewResp = await previewPromise;
    expect(previewResp.ok()).toBeTruthy();
    const scriptContent: string = (await previewResp.json()).script.content;
    localTarget.setMiddlewareFromCode(scriptContent, 'noone-db-reg-middleware.js');

    await page.getByTestId('generator-pair-site-btn').click();
    await page.getByTestId('create-site-name').fill('DB Regression Node');
    await page.getByTestId('create-site-endpoint').fill(localTarget.url);
    const createSitePromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const siteId: string = (await (await createSitePromise).json()).site.id;
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

    await page.goto(`${baseURL}/sites/${siteId}?tab=database`);
    await expect(page.getByTestId('database-view')).toBeVisible({ timeout: 20_000 });

    // N-08 & J-07: Connect :memory: via Node 22 built-in node:sqlite and run imported SQL file
    await page.getByTestId('db-empty-new-conn-btn').click();
    await expect(page.getByTestId('db-connection-dialog')).toBeVisible();
    await page.getByTestId('db-conn-name-input').fill('Memory SQLite');
    await page.getByTestId('db-conn-engine-select').selectOption('sqlite');
    await page.getByTestId('db-conn-sqlite-path-input').fill(':memory:');
    await page.getByTestId('db-conn-test-btn').click();
    await expect(page.getByTestId('db-conn-test-success')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('db-conn-save-btn').click();
    await expect(page.getByTestId('db-connection-dialog')).toHaveCount(0);

    // N-11: Exports popover disables Start when no table or SQL target exists
    await page.getByTestId('db-export-popover-trigger').click();
    await expect(page.getByTestId('db-export-start-btn')).toBeDisabled();
    await expect(page.getByTestId('db-export-hint')).toBeVisible();
    await page.keyboard.press('Escape');

    // J-13: Import a local .sql file into a new Query tab and execute it against :memory:
    await page.getByTestId('db-new-query-tab-btn').click();
    await expect(page.getByTestId('db-query-import-sql-btn')).toBeVisible();
    const sqlFilePath = path.join(sandboxDir, 'import-regression.sql');
    fs.writeFileSync(
      sqlFilePath,
      "CREATE TABLE mem_items (id INTEGER PRIMARY KEY, label TEXT);\nINSERT INTO mem_items (id, label) VALUES (1, 'imported-ok');\nSELECT id, label FROM mem_items;\n",
      'utf8'
    );
    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      page.getByTestId('db-query-import-sql-btn').click(),
    ]);
    await chooser.setFiles(sqlFilePath);
    await expect(page.getByTestId('db-sql-textarea')).toHaveValue(/imported-ok/);
    await page.getByTestId('db-query-run-all-btn').click();
    await expect(page.getByTestId('db-query-result-tab-2')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('db-query-result-tab-2').click();
    await expect(page.getByTestId('db-data-grid')).toContainText('imported-ok', {
      timeout: 15_000,
    });

    // N-10: Delete the last connection and verify clean reset back to empty state
    await page.getByTestId('db-connection-switcher').click();
    await page
      .locator('[data-testid^="db-connection-option-"]')
      .filter({ hasText: 'Memory SQLite' })
      .locator('[data-testid^="db-edit-connection-"]')
      .click();
    await expect(page.getByTestId('db-connection-dialog')).toBeVisible();
    await page.getByTestId('db-conn-delete-btn').click();
    await page.getByTestId('db-conn-delete-confirm-btn').click();
    await expect(page.getByTestId('db-empty-new-conn-btn')).toBeVisible({ timeout: 15_000 });
    expect(pageErrors).toEqual([]);
  } finally {
    await localTarget.stop();
  }
});
