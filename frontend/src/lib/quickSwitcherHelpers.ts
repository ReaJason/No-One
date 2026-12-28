import { flattenGroupOptions, type GroupSelectOption } from './site/siteGroups.ts';
import { DEFAULT_GROUP_ID, type Site, type SiteGroup, type SiteTab } from '../types.ts';

export const SITE_WORKSPACE_TAB_ORDER: readonly SiteTab[] = [
  'diagnostics',
  'files',
  'terminal',
  'database',
  'portscan',
  'procnet',
  'http_repeater',
  'recon',
  'container',
  'dotnet_exec',
  'java_exec',
  'java_inspector',
  'plugins',
];

export const SITE_TAB_SEARCH_ALIASES: Readonly<Record<SiteTab, readonly string[]>> = {
  diagnostics: ['diagnostics', 'system diagnostics', 'diag'],
  files: ['files', 'file manager', 'fs', 'fm'],
  terminal: ['terminal', 'shell', 'cmd', 'command'],
  database: ['database', 'db', 'sql'],
  portscan: ['portscan', 'port scan', 'risk port scan', 'ports'],
  procnet: ['procnet', 'processes & net', 'processes & ports', 'process', 'netstat'],
  http_repeater: ['http_repeater', 'http repeater', 'repeater', 'http'],
  recon: ['recon', 'network recon', 'discovery'],
  container: ['container', 'component', 'connector', 'servlet', 'filter'],
  dotnet_exec: [
    'dotnet_exec',
    'dotnet exec',
    '.net exec',
    '.net code exec',
    'code exec',
    'csharp',
    'c#',
    'assembly',
    'roslyn',
    'exec',
  ],
  java_exec: ['java_exec', 'java exec', 'code exec', 'exec'],
  java_inspector: ['java_inspector', 'java inspector', 'inspector', 'jvm'],
  plugins: ['plugins', 'plugin', 'extensions'],
};

export function canSiteUseTab(
  site: Pick<Site, 'archived_at' | 'endpoint' | 'credential_bound' | 'status' | 'runtime'>,
  tab: SiteTab,
  cachedMode = false
): boolean {
  if (tab === 'diagnostics') return true;
  const toolsOk =
    cachedMode ||
    (!site.archived_at &&
      Boolean(site.endpoint) &&
      site.credential_bound &&
      site.status !== 'pending_deploy');
  if (!toolsOk) return false;
  if (tab === 'files' || tab === 'terminal') {
    return site.runtime !== 'asp';
  }
  if (tab === 'container') {
    return site.runtime === 'java' || site.runtime === 'dotnet';
  }
  if (tab === 'dotnet_exec') {
    return site.runtime === 'dotnet';
  }
  if (tab === 'java_exec' || tab === 'java_inspector') {
    return site.runtime === 'java';
  }
  return true;
}

export function getEligibleSiteTabs(
  site: Pick<Site, 'archived_at' | 'endpoint' | 'credential_bound' | 'status' | 'runtime'>,
  cachedMode = false
): SiteTab[] {
  return SITE_WORKSPACE_TAB_ORDER.filter((tab) => canSiteUseTab(site, tab, cachedMode));
}

export function matchesSiteToolQuery(
  tab: SiteTab,
  label: string,
  openLabel: string,
  query: string
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  if (label.toLowerCase().includes(q) || openLabel.toLowerCase().includes(q)) {
    return true;
  }
  return SITE_TAB_SEARCH_ALIASES[tab].some((alias) => alias.includes(q));
}

export function filterQuickGroups(
  groups: SiteGroup[],
  defaultGroupLabel: string,
  query: string
): GroupSelectOption[] {
  const allOpts = flattenGroupOptions(groups, {
    includeDefault: true,
    defaultLabel: defaultGroupLabel,
  });
  if (!allOpts.some((g) => g.id === DEFAULT_GROUP_ID)) {
    allOpts.unshift({ id: DEFAULT_GROUP_ID, pathLabel: defaultGroupLabel });
  }
  const q = query.trim().toLowerCase();
  if (!q) return allOpts;
  return allOpts.filter((g) => g.pathLabel.toLowerCase().includes(q));
}

export interface QuickSwitcherShortcutEvent {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
  isComposing?: boolean;
  defaultPrevented?: boolean;
}

export interface QuickSwitcherShortcutGuardOptions {
  isMac: boolean;
  quickOpen: boolean;
  isEditableTarget: boolean;
  hasBlockingModal: boolean;
}

export type QuickSwitcherShortcutAction = 'open' | 'close' | 'ignore';

export function resolveQuickSwitcherShortcutAction(
  event: QuickSwitcherShortcutEvent,
  options: QuickSwitcherShortcutGuardOptions
): QuickSwitcherShortcutAction {
  if (event.isComposing || event.key === 'Process' || event.defaultPrevented) {
    return 'ignore';
  }
  const mod = options.isMac ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
  if (!mod || event.altKey || event.shiftKey || event.key.toLowerCase() !== 'k') {
    return 'ignore';
  }
  if (options.quickOpen) {
    return 'close';
  }
  if (options.isEditableTarget || options.hasBlockingModal) {
    return 'ignore';
  }
  return 'open';
}
