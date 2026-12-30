import { isSettingsTab, type SettingsTab } from './settingsTabs.ts';

export type HubTab =
  | 'home'
  | 'sites'
  | 'generator'
  | 'traffic-profiles'
  | 'relay-pipelines'
  | 'tunnel-proxies'
  | 'mcp'
  | 'local'
  | 'settings';

export type HubAction = 'new-site';

export interface HubRouteState {
  tab: HubTab;
  groupId: string | null;
  settingsTab: SettingsTab;
  action?: HubAction;
}

function isHubAction(raw: string | null): raw is HubAction {
  return raw === 'new-site';
}

export function parseHubRoute(search: string, pathname = '/'): HubRouteState {
  const normalizedPath = pathname.replace(/\/+$/, '') || '/';
  if (normalizedPath === '/tunnel-proxies') {
    return {
      tab: 'tunnel-proxies',
      groupId: null,
      settingsTab: 'appearance',
    };
  }
  const params = new URLSearchParams(search);
  const rawTab = params.get('tab');
  const rawGroupId = params.get('group')?.trim() || null;
  const rawSettingsTab = params.get('settingsTab');
  const rawAction = params.get('action');
  const actionPatch = isHubAction(rawAction) ? { action: rawAction } : {};

  if (rawTab === 'sites' && rawGroupId) {
    return {
      tab: 'sites',
      groupId: rawGroupId,
      settingsTab: 'appearance',
      ...actionPatch,
    };
  }
  if (
    rawTab === 'generator' ||
    rawTab === 'traffic-profiles' ||
    rawTab === 'relay-pipelines' ||
    rawTab === 'tunnel-proxies' ||
    rawTab === 'mcp' ||
    rawTab === 'local'
  ) {
    return {
      tab: rawTab,
      groupId: null,
      settingsTab: 'appearance',
      ...actionPatch,
    };
  }
  if (rawTab === 'settings') {
    return {
      tab: 'settings',
      groupId: null,
      settingsTab: isSettingsTab(rawSettingsTab) ? rawSettingsTab : 'appearance',
      ...actionPatch,
    };
  }
  return {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
    ...actionPatch,
  };
}

export function buildHubRouteUrl(
  route: HubRouteState,
  options: { pathname?: string; hash?: string } = {}
): string {
  const pathname = options.pathname || '/';
  const hash = options.hash || '';
  const params = new URLSearchParams();

  if (route.tab === 'tunnel-proxies' && !route.action) {
    return `/tunnel-proxies${hash}`;
  }

  if (route.tab === 'sites') {
    const groupId = route.groupId?.trim();
    if (groupId) {
      params.set('tab', 'sites');
      params.set('group', groupId);
    }
  } else if (
    route.tab === 'generator' ||
    route.tab === 'traffic-profiles' ||
    route.tab === 'relay-pipelines' ||
    route.tab === 'tunnel-proxies' ||
    route.tab === 'mcp' ||
    route.tab === 'local'
  ) {
    params.set('tab', route.tab);
  } else if (route.tab === 'settings') {
    params.set('tab', 'settings');
    if (route.settingsTab !== 'appearance') {
      params.set('settingsTab', route.settingsTab);
    }
  }

  if (route.action) {
    params.set('action', route.action);
  }

  const query = params.toString();
  return `${pathname}${query ? `?${query}` : ''}${hash}`;
}

export interface ResolvedSiteRoute {
  siteId: string;
  canonicalUrl?: string;
}

export function resolveSiteRouteFromLocation(
  pathname: string,
  search = '',
  hash = ''
): ResolvedSiteRoute | null {
  const match = pathname.match(/^\/sites\/([^/]+)\/?$/);
  if (match) {
    try {
      return { siteId: decodeURIComponent(match[1]) };
    } catch {
      return { siteId: match[1] };
    }
  }
  if (pathname === '/' || pathname === '') {
    const params = new URLSearchParams(search);
    const rawSite = params.get('site')?.trim();
    if (rawSite) {
      params.delete('site');
      const remaining = params.toString();
      const nextSearch = remaining ? `?${remaining}` : '';
      return {
        siteId: rawSite,
        canonicalUrl: `/sites/${encodeURIComponent(rawSite)}${nextSearch}${hash}`,
      };
    }
  }
  return null;
}

export interface HubDocumentTitleInput {
  tab: HubTab;
  pageTitle: string;
  selectedGroupPath?: string | null;
  settingsTabLabel?: string | null;
  appName?: string;
}

export function formatHubDocumentTitle({
  tab,
  pageTitle,
  selectedGroupPath,
  settingsTabLabel,
  appName = 'NoOne',
}: HubDocumentTitleInput): string {
  const trimmedPage = pageTitle.trim();
  if (tab === 'settings') {
    const trimmedSub = settingsTabLabel?.trim();
    if (trimmedPage && trimmedSub) {
      return `${trimmedPage}: ${trimmedSub} - ${appName}`;
    }
  }
  if (tab === 'sites') {
    const trimmedGroup = selectedGroupPath?.trim();
    if (trimmedGroup) {
      return `${trimmedGroup} - ${appName}`;
    }
  }
  return trimmedPage ? `${trimmedPage} - ${appName}` : appName;
}
