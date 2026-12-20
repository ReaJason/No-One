import { isSettingsTab, type SettingsTab } from './settingsTabs.ts';

export type HubTab =
  | 'home'
  | 'sites'
  | 'generator'
  | 'traffic-profiles'
  | 'mcp'
  | 'local'
  | 'settings';

export interface HubRouteState {
  tab: HubTab;
  groupId: string | null;
  settingsTab: SettingsTab;
}

export function parseHubRoute(search: string): HubRouteState {
  const params = new URLSearchParams(search);
  const rawTab = params.get('tab');
  const rawGroupId = params.get('group')?.trim() || null;
  const rawSettingsTab = params.get('settingsTab');

  if (rawTab === 'sites' && rawGroupId) {
    return {
      tab: 'sites',
      groupId: rawGroupId,
      settingsTab: 'appearance',
    };
  }
  if (
    rawTab === 'generator' ||
    rawTab === 'traffic-profiles' ||
    rawTab === 'mcp' ||
    rawTab === 'local'
  ) {
    return {
      tab: rawTab,
      groupId: null,
      settingsTab: 'appearance',
    };
  }
  if (rawTab === 'settings') {
    return {
      tab: 'settings',
      groupId: null,
      settingsTab: isSettingsTab(rawSettingsTab) ? rawSettingsTab : 'appearance',
    };
  }
  return {
    tab: 'home',
    groupId: null,
    settingsTab: 'appearance',
  };
}

export function buildHubRouteUrl(
  route: HubRouteState,
  options: { pathname?: string; hash?: string } = {}
): string {
  const pathname = options.pathname || '/';
  const hash = options.hash || '';
  const params = new URLSearchParams();

  if (route.tab === 'sites') {
    const groupId = route.groupId?.trim();
    if (groupId) {
      params.set('tab', 'sites');
      params.set('group', groupId);
    }
  } else if (
    route.tab === 'generator' ||
    route.tab === 'traffic-profiles' ||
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

  const query = params.toString();
  return `${pathname}${query ? `?${query}` : ''}${hash}`;
}
