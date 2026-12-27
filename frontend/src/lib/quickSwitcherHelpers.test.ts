import assert from 'node:assert/strict';
import test from 'node:test';

import {
  SITE_WORKSPACE_TAB_ORDER,
  filterQuickGroups,
  getEligibleSiteTabs,
  matchesSiteToolQuery,
} from './quickSwitcherHelpers.ts';
import type { Site, SiteGroup } from '../types.ts';

function makeSite(overrides: Partial<Site> = {}): Site {
  return {
    id: 'site-1',
    name: 'prod-java-01',
    runtime: 'java',
    endpoint: 'http://127.0.0.1:8080/api',
    credential_bound: true,
    status: 'connected',
    group_id: 'default',
    group_name: 'Default',
    archived_at: undefined,
    ...overrides,
  } as Site;
}

test('getEligibleSiteTabs indexes all 12 tabs for Java and filters by runtime', () => {
  const javaTabs = getEligibleSiteTabs(makeSite({ runtime: 'java' }));
  assert.deepEqual(javaTabs, [...SITE_WORKSPACE_TAB_ORDER]);
  assert.equal(javaTabs.length, 12);

  const dotnetTabs = getEligibleSiteTabs(makeSite({ runtime: 'dotnet' }));
  assert.equal(dotnetTabs.includes('container'), true);
  assert.equal(dotnetTabs.includes('java_exec'), false);
  assert.equal(dotnetTabs.includes('java_inspector'), false);
  assert.equal(dotnetTabs.length, 10);

  const phpTabs = getEligibleSiteTabs(makeSite({ runtime: 'php' }));
  assert.equal(phpTabs.includes('portscan'), true);
  assert.equal(phpTabs.includes('procnet'), true);
  assert.equal(phpTabs.includes('http_repeater'), true);
  assert.equal(phpTabs.includes('container'), false);
  assert.equal(phpTabs.length, 9);

  const aspTabs = getEligibleSiteTabs(makeSite({ runtime: 'asp' }));
  assert.equal(aspTabs.includes('files'), false);
  assert.equal(aspTabs.includes('terminal'), false);
  assert.equal(aspTabs.includes('portscan'), true);
  assert.equal(aspTabs.includes('plugins'), true);
  assert.equal(aspTabs.length, 7);
});

test('getEligibleSiteTabs restricts offline/pending sites to diagnostics unless cachedMode is active', () => {
  const pendingSite = makeSite({ status: 'pending_deploy' });
  assert.deepEqual(getEligibleSiteTabs(pendingSite, false), ['diagnostics']);
  assert.equal(getEligibleSiteTabs(pendingSite, true).length, 12);

  const archivedSite = makeSite({ archived_at: '2026-01-01T00:00:00Z' });
  assert.deepEqual(getEligibleSiteTabs(archivedSite, false), ['diagnostics']);
  assert.equal(getEligibleSiteTabs(archivedSite, true).length, 12);
});

test('matchesSiteToolQuery matches localized labels and canonical tool names', () => {
  assert.equal(
    matchesSiteToolQuery('java_inspector', 'Java Inspector', 'Open Java Inspector', 'ins'),
    true
  );
  assert.equal(matchesSiteToolQuery('java_exec', 'Code Exec', 'Open Java Exec', 'Java Exec'), true);
  assert.equal(
    matchesSiteToolQuery('portscan', 'Risk Port Scan', 'Open Risk Port Scan', 'Port Scan'),
    true
  );
  assert.equal(
    matchesSiteToolQuery(
      'procnet',
      'Processes & Ports',
      'Open Processes & Ports',
      'Processes & Net'
    ),
    true
  );
  assert.equal(
    matchesSiteToolQuery('http_repeater', 'HTTP Repeater', 'Open HTTP Repeater', 'HTTP Repeater'),
    true
  );
  assert.equal(matchesSiteToolQuery('container', 'Container', 'Open Container', 'Container'), true);
  assert.equal(matchesSiteToolQuery('plugins', 'Plugins', 'Open Plugins', 'Plugins'), true);
  assert.equal(matchesSiteToolQuery('plugins', 'Plugins', 'Open Plugins', 'database'), false);
});

test('filterQuickGroups keeps Default group visible when query is empty and no custom groups exist', () => {
  const onlyDefault: SiteGroup[] = [
    {
      id: 'default',
      name: 'Default',
      parent_id: null,
      sort_order: 0,
      is_default: true,
      created_at: '2026-01-01T00:00:00Z',
      site_count: 0,
    },
  ];
  const emptyQueryResult = filterQuickGroups(onlyDefault, 'Default', '');
  assert.equal(emptyQueryResult.length, 1);
  assert.equal(emptyQueryResult[0]?.id, 'default');
  assert.equal(emptyQueryResult[0]?.pathLabel, 'Default');

  const noGroupsResult = filterQuickGroups([], 'Default', '');
  assert.equal(noGroupsResult.length, 1);
  assert.equal(noGroupsResult[0]?.id, 'default');

  const filteredOut = filterQuickGroups(onlyDefault, 'Default', 'nonexistent');
  assert.equal(filteredOut.length, 0);
});
