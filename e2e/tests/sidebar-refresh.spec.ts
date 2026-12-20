import { expect, test } from '@playwright/test';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';

async function getSessionHeaders(page: import('@playwright/test').Page) {
  const token = await page.locator('meta[name="noone-token"]').getAttribute('content');
  expect(token).toBeTruthy();
  return { 'X-NoOne-Token': token! };
}

test.describe('Sidebar Refresh Persistence E2E', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-sidebar-refresh-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('preserves every control hub sidebar selection and settings sub-tab across page reload', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    const authHeaders = await getSessionHeaders(page);
    const createGroup = async (name: string, parentId?: string) => {
      const resp = await page.request.post(`${server.baseURL}/api/groups`, {
        headers: authHeaders,
        data: parentId ? { name, parent_id: parentId } : { name },
      });
      expect(resp.ok()).toBeTruthy();
      return ((await resp.json()) as { group: { id: string } }).group.id;
    };

    const parentGroupId = await createGroup('Region East');
    const childGroupId = await createGroup('Cluster Prod', parentGroupId);

    await page.reload();
    await expect(page.getByTestId(`group-select-${parentGroupId}`)).toBeVisible();

    // 1. Default group selection persists across reload
    await page.getByTestId('group-select-default').click();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    expect(new URL(page.url()).search).toBe('?tab=sites&group=default');
    await page.reload();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    await expect(page.getByTestId('group-tree-node-default')).toHaveAttribute(
      'aria-selected',
      'true'
    );
    expect(new URL(page.url()).search).toBe('?tab=sites&group=default');

    // 2. Nested child group selection persists across reload and auto-expands ancestors
    await page.getByTestId(`group-toggle-${parentGroupId}`).click();
    await expect(page.getByTestId(`group-select-${childGroupId}`)).toBeVisible();
    await page.getByTestId(`group-select-${childGroupId}`).click();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    await expect(page.getByTestId('hub-page-title')).toContainText('Cluster Prod');
    expect(new URL(page.url()).search).toBe(`?tab=sites&group=${childGroupId}`);

    // Clear expanded groups cache to verify reload still expands ancestors of the selected group
    await page.evaluate(() => localStorage.removeItem('noone-expanded-groups'));
    await page.reload();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    await expect(page.getByTestId('hub-page-title')).toContainText('Cluster Prod');
    await expect(page.getByTestId(`group-tree-node-${childGroupId}`)).toBeVisible();
    await expect(page.getByTestId(`group-tree-node-${childGroupId}`)).toHaveAttribute(
      'aria-selected',
      'true'
    );

    // 3. Access & Data sidebar tabs persist across reload
    const mainTabs = [
      {
        navTestId: 'nav-generator',
        viewTestId: 'generator-view',
        expectedSearch: '?tab=generator',
      },
      {
        navTestId: 'nav-traffic-profiles',
        viewTestId: 'traffic-profiles-view',
        expectedSearch: '?tab=traffic-profiles',
      },
      {
        navTestId: 'nav-mcp',
        viewTestId: 'mcp-view',
        expectedSearch: '?tab=mcp',
      },
      {
        navTestId: 'nav-local',
        viewTestId: 'local-data-view',
        expectedSearch: '?tab=local',
      },
    ] as const;

    for (const item of mainTabs) {
      await page.getByTestId(item.navTestId).click();
      await expect(page.getByTestId(item.viewTestId)).toBeVisible();
      expect(new URL(page.url()).search).toBe(item.expectedSearch);

      await page.reload();
      await expect(page.getByTestId(item.viewTestId)).toBeVisible();
      await expect(page.getByTestId(item.navTestId)).toHaveAttribute('aria-current', 'page');
      expect(new URL(page.url()).search).toBe(item.expectedSearch);
    }

    // 4. Settings footer sidebar item and every Settings sub-tab persist across reload
    await page.getByTestId('nav-settings').click();
    await expect(page.getByTestId('settings-view')).toBeVisible();
    await expect(page.getByTestId('settings-pane-appearance')).toBeVisible();
    expect(new URL(page.url()).search).toBe('?tab=settings');

    const settingsSubTabs = [
      'appearance',
      'opsec',
      'transfers',
      'proxy_presets',
      'process_tags',
      'portscan',
      'workspace',
      'about',
    ] as const;

    for (const subTab of settingsSubTabs) {
      await page.getByTestId(`settings-tab-${subTab}`).click();
      await expect(page.getByTestId(`settings-pane-${subTab}`)).toBeVisible();
      const expectedSearch =
        subTab === 'appearance' ? '?tab=settings' : `?tab=settings&settingsTab=${subTab}`;
      expect(new URL(page.url()).search).toBe(expectedSearch);

      await page.reload();
      await expect(page.getByTestId('settings-view')).toBeVisible();
      await expect(page.getByTestId(`settings-pane-${subTab}`)).toBeVisible();
      await expect(page.getByTestId(`settings-tab-${subTab}`)).toHaveAttribute(
        'aria-current',
        'true'
      );
      await expect(page.getByTestId('nav-settings')).toHaveAttribute('aria-current', 'page');
      expect(new URL(page.url()).search).toBe(expectedSearch);
    }

    // 5. Returning to Home clears query parameters and stays on Home across reload
    await page.getByTestId('nav-home').click();
    await expect(page.getByTestId('home-view')).toBeVisible();
    expect(new URL(page.url()).search).toBe('');
    await page.reload();
    await expect(page.getByTestId('home-view')).toBeVisible();
    expect(new URL(page.url()).search).toBe('');

    expect(consoleErrors).toEqual([]);
  });

  test('falls back cleanly to Home and canonicalizes URL when selected group is deleted or route params are invalid', async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on('pageerror', (e) => consoleErrors.push(e.message));
    page.on('console', (m) => {
      if (m.type() === 'error') consoleErrors.push(m.text());
    });

    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    const authHeaders = await getSessionHeaders(page);
    const createResp = await page.request.post(`${server.baseURL}/api/groups`, {
      headers: authHeaders,
      data: { name: 'Ephemeral Group' },
    });
    expect(createResp.ok()).toBeTruthy();
    const { group } = (await createResp.json()) as { group: { id: string } };

    await page.reload();
    await page.getByTestId(`group-select-${group.id}`).click();
    await expect(page.getByTestId('sites-view')).toBeVisible();
    expect(new URL(page.url()).search).toBe(`?tab=sites&group=${group.id}`);

    // Delete the group via API then reload -> must fall back to Home and clear stale query params
    const delResp = await page.request.delete(`${server.baseURL}/api/groups/${group.id}`, {
      headers: authHeaders,
    });
    expect(delResp.ok()).toBeTruthy();

    await page.reload();
    await expect(page.getByTestId('home-view')).toBeVisible();
    await expect.poll(() => new URL(page.url()).search).toBe('');

    // Invalid query parameters also normalize cleanly to Home
    for (const badQuery of ['/?tab=unknown', '/?tab=sites', '/?tab=sites&group=non-existent']) {
      await page.goto(`${server.baseURL}${badQuery}`);
      await expect(page.getByTestId('home-view')).toBeVisible();
      await expect.poll(() => new URL(page.url()).search).toBe('');
    }

    expect(consoleErrors).toEqual([]);
  });
});
