import { expect, test } from '@playwright/test';

import { installClipboardSpy, readCopiedText } from './helpers/clipboard';
import { startSpawnedNodeTarget, type SpawnedNodeTarget } from './helpers/nodeMiddleware';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  ensureAdvancedOptionsExpanded,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

let wsA: HeadlessServerHandle | null = null;
let wsB: HeadlessServerHandle | null = null;
let nodeTarget: SpawnedNodeTarget | null = null;

test.beforeAll(async () => {
  [wsA, wsB] = await Promise.all([
    startHeadlessServer('noone-share-wsA-', { env: { NOONE_LOG_STDERR: '0' } }),
    startHeadlessServer('noone-share-wsB-', { env: { NOONE_LOG_STDERR: '0' } }),
  ]);
});

test.afterAll(async () => {
  await nodeTarget?.stop();
  nodeTarget = null;
  await Promise.all([wsA?.stop(), wsB?.stop()]);
  wsA = null;
  wsB = null;
});

test('Team member shares live site link from Workspace A and teammate imports & connects in Workspace B', async ({
  browser,
  browserName,
}) => {
  if (!wsA || !wsB) throw new Error('workspaces not initialized');

  const ctxA = await browser.newContext();
  const ctxB = await browser.newContext();
  if (browserName === 'chromium') {
    await ctxA.grantPermissions(['clipboard-read', 'clipboard-write']);
    await ctxB.grantPermissions(['clipboard-read', 'clipboard-write']);
  }

  await installClipboardSpy(ctxA);
  await installClipboardSpy(ctxB);
  const pageA = await ctxA.newPage();
  const pageB = await ctxB.newPage();

  const errorsA: string[] = [];
  const errorsB: string[] = [];
  pageA.on('pageerror', (e) => errorsA.push(e.message));
  pageB.on('pageerror', (e) => errorsB.push(e.message));

  try {
    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageA.getByTestId('open-import-site-btn')).toBeVisible();

    await openGenerator(pageA);
    await selectWizardRuntime(pageA, 'nodejs');

    const previewResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('builtin-generate-btn').click();
    const previewRes = await previewResPromise;
    expect(previewRes.ok()).toBeTruthy();
    const previewBody = (await previewRes.json()) as { script: { content: string } };

    nodeTarget = await startSpawnedNodeTarget(previewBody.script.content, {
      prefix: 'noone-share-node-',
    });

    await pageA.getByTestId('generator-pair-site-btn').click();
    await expect(pageA.getByTestId('create-site-modal')).toBeVisible();

    await pageA.getByTestId('create-site-endpoint').fill(nodeTarget.url);
    await pageA.getByTestId('create-site-name').fill('Shared-Node-Prod');
    await ensureAdvancedOptionsExpanded(pageA);
    await pageA.getByTestId('create-site-proxy').fill('http://127.0.0.1:19999');

    const createResPromise = pageA.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await pageA.getByTestId('create-site-submit').click();
    const createRes = await createResPromise;
    expect(createRes.ok()).toBeTruthy();
    const createdSite = ((await createRes.json()) as { site: { id: string } }).site;

    await pageA.goto(wsA.baseURL);
    await expect(pageA.getByTestId(`site-row-${createdSite.id}`)).toBeVisible();
    await pageA.getByTestId(`site-actions-menu-${createdSite.id}`).click();
    await pageA.getByTestId(`share-site-${createdSite.id}`).click();

    await expect.poll(() => readCopiedText(pageA)).toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    const linkWithLoopbackProxy = await readCopiedText(pageA);

    await expect(pageA.getByTestId('toast-copy-share-without-proxy-btn')).toBeVisible();
    await pageA.getByTestId('toast-copy-share-without-proxy-btn').click();
    await expect
      .poll(async () => {
        const current = await readCopiedText(pageA);
        return current !== linkWithLoopbackProxy && current.startsWith('noone://site/v1/');
      })
      .toBe(true);
    const linkWithoutProxy = await readCopiedText(pageA);

    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('empty-sites-hint')).toBeVisible();
    await expect(pageB.getByTestId('open-import-site-btn')).toBeVisible();
    await pageB.getByTestId('open-create-site-btn').click();
    await expect(pageB.getByTestId('create-site-modal')).toBeVisible();
    await pageB.getByTestId('create-site-switch-import-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    await pageB
      .getByTestId('import-site-textarea')
      .fill(`Hey teammate, hop onto this node:\n${linkWithLoopbackProxy}\nLet me know when done!`);

    await expect(pageB.getByTestId('import-preview-item-0')).toBeVisible();
    await expect(pageB.getByTestId('import-preview-item-0')).toContainText('Shared-Node-Prod');
    await expect(pageB.getByTestId('import-site-proxy-mode')).toBeVisible();

    await pageB.getByTestId('import-site-proxy-mode').selectOption('clear');
    await pageB.getByTestId('import-site-name-input').fill('Imported-Node-Prod');

    const popupPromise = pageB.waitForEvent('popup');
    await pageB.getByTestId('import-site-submit-enter-btn').click();
    const workspacePageB = await popupPromise;
    workspacePageB.on('pageerror', (e) => errorsB.push(e.message));

    await expect(workspacePageB).toHaveURL(/\/sites\/site_/);
    await expect(workspacePageB.getByTestId('site-connection-trigger')).toBeVisible();
    await expect(workspacePageB.getByTestId('collect-snapshot-btn')).toBeVisible({
      timeout: 15_000,
    });
    await expect(workspacePageB.getByTestId('snapshot-detail-panel')).toBeVisible({
      timeout: 15_000,
    });

    await workspacePageB.getByTestId('site-connection-trigger').click();
    await expect(workspacePageB.getByTestId('site-connection-popover')).toBeVisible();
    await workspacePageB.getByTestId('workspace-share-site-btn').click();
    await expect
      .poll(() => readCopiedText(workspacePageB))
      .toMatch(/^noone:\/\/site\/v1\/[A-Za-z0-9_-]+$/);
    await workspacePageB.close();

    await pageB.goto(wsB.baseURL);
    await expect(pageB.getByTestId('sites-table')).toContainText('Imported-Node-Prod');
    await pageB.getByTestId('open-import-site-btn').first().click();
    await expect(pageB.getByTestId('import-site-modal')).toBeVisible();

    await pageB.getByTestId('import-site-textarea').fill(linkWithoutProxy);
    await expect(pageB.getByTestId('import-conflict-badge-0')).toBeVisible();
    await expect(pageB.getByTestId('import-site-conflict-policy')).toHaveValue('update_existing');

    await pageB.getByTestId('import-site-submit-btn').click();
    await expect(pageB.getByTestId('import-site-modal')).toBeHidden();

    await expect(pageB.locator('[data-testid^="site-row-"]')).toHaveCount(1);
    await expect(pageB.getByTestId('sites-table')).toContainText('Shared-Node-Prod');

    expect(errorsA).toEqual([]);
    expect(errorsB).toEqual([]);
  } finally {
    await ctxA.close();
    await ctxB.close();
  }
});
