import assert from 'node:assert/strict';
import test from 'node:test';

import { buildHubRouteUrl, parseHubRoute } from './hubRoute.ts';

test('parseHubRoute parses all sidebar tabs and falls back to home on invalid input', () => {
  assert.deepEqual(parseHubRoute(''), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=unknown'), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=sites'), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=sites&group=   '), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=sites&group=grp-alpha'), {
    tab: 'sites',
    groupId: 'grp-alpha',
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=generator'), {
    tab: 'generator',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=traffic-profiles'), {
    tab: 'traffic-profiles',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=mcp'), {
    tab: 'mcp',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=local'), {
    tab: 'local',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=settings'), {
    tab: 'settings',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=settings&settingsTab=proxy_presets'), {
    tab: 'settings',
    groupId: null,
    settingsTab: 'proxy_presets',
  });
  assert.deepEqual(parseHubRoute('?tab=settings&settingsTab=invalid'), {
    tab: 'settings',
    groupId: null,
    settingsTab: 'appearance',
  });
});

test('buildHubRouteUrl serializes canonical URLs and round-trips through parseHubRoute', () => {
  assert.equal(buildHubRouteUrl({ tab: 'home', groupId: null, settingsTab: 'appearance' }), '/');
  assert.equal(buildHubRouteUrl({ tab: 'sites', groupId: null, settingsTab: 'appearance' }), '/');
  assert.equal(
    buildHubRouteUrl({ tab: 'sites', groupId: 'grp-prod/a', settingsTab: 'proxy_presets' }),
    '/?tab=sites&group=grp-prod%2Fa'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'generator', groupId: 'grp-1', settingsTab: 'about' }),
    '/?tab=generator'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'traffic-profiles', groupId: 'grp-1', settingsTab: 'about' }),
    '/?tab=traffic-profiles'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'mcp', groupId: null, settingsTab: 'appearance' }),
    '/?tab=mcp'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'local', groupId: null, settingsTab: 'appearance' }),
    '/?tab=local'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'settings', groupId: null, settingsTab: 'appearance' }),
    '/?tab=settings'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'settings', groupId: 'grp-1', settingsTab: 'process_tags' }),
    '/?tab=settings&settingsTab=process_tags'
  );
  assert.equal(
    buildHubRouteUrl(
      { tab: 'mcp', groupId: null, settingsTab: 'appearance' },
      { pathname: '/', hash: '#section' }
    ),
    '/?tab=mcp#section'
  );

  const cases = [
    { tab: 'home', groupId: null, settingsTab: 'appearance' },
    { tab: 'sites', groupId: 'grp-default', settingsTab: 'appearance' },
    { tab: 'sites', groupId: 'grp-nested-1', settingsTab: 'appearance' },
    { tab: 'generator', groupId: null, settingsTab: 'appearance' },
    { tab: 'traffic-profiles', groupId: null, settingsTab: 'appearance' },
    { tab: 'mcp', groupId: null, settingsTab: 'appearance' },
    { tab: 'local', groupId: null, settingsTab: 'appearance' },
    { tab: 'settings', groupId: null, settingsTab: 'appearance' },
    { tab: 'settings', groupId: null, settingsTab: 'transfers' },
    { tab: 'settings', groupId: null, settingsTab: 'proxy_presets' },
    { tab: 'settings', groupId: null, settingsTab: 'process_tags' },
    { tab: 'settings', groupId: null, settingsTab: 'portscan' },
    { tab: 'settings', groupId: null, settingsTab: 'workspace' },
    { tab: 'settings', groupId: null, settingsTab: 'about' },
  ] as const;

  for (const route of cases) {
    const built = buildHubRouteUrl(route);
    const search = built.includes('?') ? built.slice(built.indexOf('?')) : '';
    assert.deepEqual(parseHubRoute(search), route);
  }
});
