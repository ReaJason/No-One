import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildHubRouteUrl,
  formatHubDocumentTitle,
  parseHubRoute,
  resolveSiteRouteFromLocation,
} from './hubRoute.ts';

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
  assert.deepEqual(parseHubRoute('?tab=relay-pipelines'), {
    tab: 'relay-pipelines',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('', '/tunnel-proxies'), {
    tab: 'tunnel-proxies',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.deepEqual(parseHubRoute('?tab=tunnel-proxies'), {
    tab: 'tunnel-proxies',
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
    buildHubRouteUrl({ tab: 'relay-pipelines', groupId: 'grp-1', settingsTab: 'about' }),
    '/?tab=relay-pipelines'
  );
  assert.equal(
    buildHubRouteUrl({ tab: 'tunnel-proxies', groupId: null, settingsTab: 'appearance' }),
    '/tunnel-proxies'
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
    { tab: 'relay-pipelines', groupId: null, settingsTab: 'appearance' },
    { tab: 'tunnel-proxies', groupId: null, settingsTab: 'appearance' },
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
    const qIdx = built.indexOf('?');
    const pathname = qIdx >= 0 ? built.slice(0, qIdx) : built;
    const search = qIdx >= 0 ? built.slice(qIdx) : '';
    assert.deepEqual(parseHubRoute(search, pathname), route);
  }
});

test('resolveSiteRouteFromLocation supports canonical /sites/:id and direct /?site=:id&tab=... links', () => {
  assert.deepEqual(resolveSiteRouteFromLocation('/sites/site_123', '?tab=database', '#tok'), {
    siteId: 'site_123',
  });
  assert.deepEqual(
    resolveSiteRouteFromLocation(
      '/',
      '?site=site_29b2a9502c12b65f&tab=database',
      '#noone-dev-token=abc'
    ),
    {
      siteId: 'site_29b2a9502c12b65f',
      canonicalUrl: '/sites/site_29b2a9502c12b65f?tab=database#noone-dev-token=abc',
    }
  );
  assert.deepEqual(resolveSiteRouteFromLocation('/', '?site=site_abc', ''), {
    siteId: 'site_abc',
    canonicalUrl: '/sites/site_abc',
  });
  assert.equal(resolveSiteRouteFromLocation('/', '?tab=settings', ''), null);
  assert.equal(resolveSiteRouteFromLocation('/', '?site=   ', ''), null);
});

test('parseHubRoute and buildHubRouteUrl support action=new-site and ignore unknown actions', () => {
  assert.deepEqual(parseHubRoute('?action=new-site'), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
    action: 'new-site',
  });
  assert.deepEqual(parseHubRoute('?action=invalid'), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  });
  assert.equal(
    buildHubRouteUrl({
      tab: 'home',
      groupId: null,
      settingsTab: 'appearance',
      action: 'new-site',
    }),
    '/?action=new-site'
  );
  assert.deepEqual(parseHubRoute('?action=new-site', '/'), {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
    action: 'new-site',
  });
});

test('formatHubDocumentTitle formats route, group path, and settings tab titles', () => {
  assert.equal(formatHubDocumentTitle({ tab: 'home', pageTitle: 'Home' }), 'Home - NoOne');
  assert.equal(
    formatHubDocumentTitle({
      tab: 'sites',
      pageTitle: 'Home',
      selectedGroupPath: 'Prod / Web',
    }),
    'Prod / Web - NoOne'
  );
  assert.equal(
    formatHubDocumentTitle({
      tab: 'sites',
      pageTitle: 'Home',
      selectedGroupPath: null,
    }),
    'Home - NoOne'
  );
  assert.equal(
    formatHubDocumentTitle({ tab: 'generator', pageTitle: 'Generator' }),
    'Generator - NoOne'
  );
  assert.equal(
    formatHubDocumentTitle({
      tab: 'settings',
      pageTitle: 'Settings',
      settingsTabLabel: 'Appearance',
    }),
    'Settings: Appearance - NoOne'
  );
  assert.equal(
    formatHubDocumentTitle({
      tab: 'settings',
      pageTitle: 'Settings',
      settingsTabLabel: '',
    }),
    'Settings - NoOne'
  );
});
