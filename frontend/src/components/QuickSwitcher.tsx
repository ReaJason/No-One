import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  ArrowUpRight01Icon,
  Audit02Icon,
  BinocularsIcon,
  CodeIcon,
  CommandLineIcon,
  CpuIcon,
  Database01Icon,
  Database02Icon,
  Folder01Icon,
  Globe02Icon,
  Home01Icon,
  McpServerIcon,
  PlusSignIcon,
  PuzzleIcon,
  Radar01Icon,
  RefreshIcon,
  Route01Icon,
  Search01Icon,
  Settings01Icon,
  TestTube01Icon,
  VenetianMaskIcon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import type { HubTab } from '@/lib/hubRoute';
import { EmptyState } from '@/components/empty/EmptyState';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import {
  filterQuickGroups,
  getEligibleSiteTabs,
  matchesSiteToolQuery,
} from '@/lib/quickSwitcherHelpers';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { buildGroupPathMap } from '@/lib/site/siteGroups';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { TooltipGroup, TooltipGroupStrip, TooltipLabel } from '@/components/ui/tooltip';
import { DEFAULT_GROUP_ID, type Site, type SiteGroup, type SiteTab } from '@/types';
import { cn } from 'cn';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sites: Site[];
  groups: SiteGroup[];
  openSiteIds: Set<string>;
  onEnterSite: (site: Site, tab?: SiteTab) => void;
  onSelectGroup: (groupId: string) => void;
  onSwitchHubTab: (tab: HubTab) => void;
  currentSite?: Site | null;
  currentSiteTab?: SiteTab;
  currentSiteCachedMode?: boolean;
  currentSiteGateActive?: boolean;
  onSelectCurrentSiteTab?: (tab: SiteTab) => void;
  onNewSite?: () => void;
  onGenerateArtifact?: () => void;
  onOpenSiteSettings?: () => void;
  onOpenConnectionInspector?: () => void;
  onRefreshSiteStatus?: () => void;
}

interface SiteQuickTool {
  tab: SiteTab;
  label: string;
  openLabel: string;
  icon: typeof Activity01Icon;
  testId?: string;
}

interface QuickActionItem {
  id: string;
  label: string;
  keywords: readonly string[];
  icon: typeof Activity01Icon;
  run: () => void;
}

const SITE_TAB_ICON: Readonly<Record<SiteTab, typeof Activity01Icon>> = {
  diagnostics: Activity01Icon,
  files: Folder01Icon,
  terminal: CommandLineIcon,
  database: Database02Icon,
  portscan: Radar01Icon,
  procnet: CpuIcon,
  http_repeater: Globe02Icon,
  recon: BinocularsIcon,
  container: Database01Icon,
  dotnet_exec: CodeIcon,
  java_exec: CodeIcon,
  java_inspector: Activity01Icon,
  plugins: PuzzleIcon,
};

function getSiteTabLabels(tab: SiteTab, t: TranslateFn): { label: string; openLabel: string } {
  switch (tab) {
    case 'diagnostics':
      return { label: t('nav.diagnostics'), openLabel: t('quick.open_diagnostics') };
    case 'files':
      return { label: t('nav.files'), openLabel: t('quick.open_files') };
    case 'terminal':
      return { label: t('nav.terminal'), openLabel: t('quick.open_terminal') };
    case 'database':
      return { label: t('nav.database'), openLabel: t('quick.open_database') };
    case 'portscan':
      return { label: t('nav.portscan'), openLabel: t('quick.open_portscan') };
    case 'procnet':
      return { label: t('nav.procnet'), openLabel: t('quick.open_procnet') };
    case 'http_repeater':
      return { label: t('nav.http_repeater'), openLabel: t('quick.open_http_repeater') };
    case 'recon':
      return { label: t('nav.recon'), openLabel: t('quick.open_recon') };
    case 'container':
      return { label: t('nav.container'), openLabel: t('quick.open_container') };
    case 'dotnet_exec':
      return { label: t('nav.dotnet_exec'), openLabel: t('quick.open_dotnet_exec') };
    case 'java_exec':
      return { label: t('nav.java_exec'), openLabel: t('quick.open_java_exec') };
    case 'java_inspector':
      return { label: t('nav.java_inspector'), openLabel: t('quick.open_java_inspector') };
    case 'plugins':
      return { label: t('nav.plugins'), openLabel: t('quick.open_plugins') };
  }
}

function getSiteToolTestId(siteId: string, tab: SiteTab): string | undefined {
  if (tab === 'recon') return `quick-open-recon-${siteId}`;
  if (tab === 'database') return `quick-open-db-${siteId}`;
  return undefined;
}

function buildSiteQuickTools(st: Site, t: TranslateFn, cachedMode = false): SiteQuickTool[] {
  return getEligibleSiteTabs(st, cachedMode).map((tab) => {
    const { label, openLabel } = getSiteTabLabels(tab, t);
    return {
      tab,
      label,
      openLabel,
      icon: SITE_TAB_ICON[tab],
      testId: getSiteToolTestId(st.id, tab),
    };
  });
}

export const QuickSwitcher: React.FC<Props> = ({
  open,
  onOpenChange,
  sites,
  groups,
  openSiteIds,
  onEnterSite,
  onSelectGroup,
  onSwitchHubTab,
  currentSite,
  currentSiteCachedMode = false,
  currentSiteGateActive = false,
  onSelectCurrentSiteTab,
  onNewSite,
  onGenerateArtifact,
  onOpenSiteSettings,
  onOpenConnectionInspector,
  onRefreshSiteStatus,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [activeSubToolState, setActiveSubToolState] = useState<{ key: string; index: number }>({
    key: '',
    index: -1,
  });
  const listRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
      setActiveSubToolState({ key: '', index: -1 });
    }
  }, [open]);

  const groupPathById = useMemo(
    () => buildGroupPathMap(groups, defaultGroupLabel),
    [groups, defaultGroupLabel]
  );

  const currentSiteTools = useMemo(() => {
    if (!currentSite || currentSiteGateActive) return [];
    const tools = buildSiteQuickTools(currentSite, t, currentSiteCachedMode);
    const q = query.trim();
    if (!q) return tools;
    return tools.filter((tool) => matchesSiteToolQuery(tool.tab, tool.label, tool.openLabel, q));
  }, [currentSite, currentSiteCachedMode, currentSiteGateActive, query, t]);

  const allSiteToolsById = useMemo(() => {
    const map = new Map<string, SiteQuickTool[]>();
    for (const st of sites) {
      map.set(st.id, buildSiteQuickTools(st, t));
    }
    return map;
  }, [sites, t]);

  const filteredSites = useMemo(() => {
    const q = query.trim().toLowerCase();
    const candidates = currentSite ? sites.filter((s) => s.id !== currentSite.id) : sites;
    if (!q) return candidates;
    return candidates.filter((s) => {
      const gPath = (
        groupPathById.get(s.group_id) ||
        (s.group_id === DEFAULT_GROUP_ID ? defaultGroupLabel : s.group_name) ||
        ''
      ).toLowerCase();
      if (
        s.name.toLowerCase().includes(q) ||
        s.id.toLowerCase().includes(q) ||
        s.runtime.toLowerCase().includes(q) ||
        gPath.includes(q) ||
        (s.endpoint || '').toLowerCase().includes(q)
      ) {
        return true;
      }
      const tools = allSiteToolsById.get(s.id) ?? [];
      return tools.some((tool) => matchesSiteToolQuery(tool.tab, tool.label, tool.openLabel, q));
    });
  }, [sites, currentSite, query, groupPathById, defaultGroupLabel, allSiteToolsById]);

  const quickActions = useMemo<QuickActionItem[]>(() => {
    const items: QuickActionItem[] = [];
    if (onNewSite) {
      items.push({
        id: 'new-site',
        label: t('quick.action_new_site'),
        keywords: ['new site', 'create site', 'add site', 'onboard'],
        icon: PlusSignIcon,
        run: onNewSite,
      });
    }
    if (onGenerateArtifact) {
      items.push({
        id: 'generate-artifact',
        label: t('quick.action_generate_artifact'),
        keywords: ['generate artifact', 'generator', 'payload', 'connector', 'script'],
        icon: TestTube01Icon,
        run: onGenerateArtifact,
      });
    }
    if (currentSite && onOpenSiteSettings) {
      items.push({
        id: 'site-settings',
        label: t('quick.action_site_settings'),
        keywords: ['site settings', 'settings', 'config', 'connection settings'],
        icon: Settings01Icon,
        run: onOpenSiteSettings,
      });
    }
    if (currentSite && onOpenConnectionInspector) {
      items.push({
        id: 'connection-inspector',
        label: t('quick.action_connection_inspector'),
        keywords: ['connection inspector', 'inspector', 'status', 'transport', 'proxy'],
        icon: Wifi01Icon,
        run: onOpenConnectionInspector,
      });
    }
    if (currentSite && onRefreshSiteStatus) {
      items.push({
        id: 'refresh-status',
        label: t('quick.action_refresh_status'),
        keywords: ['refresh status', 'reload', 'probe', 'test connection'],
        icon: RefreshIcon,
        run: onRefreshSiteStatus,
      });
    }
    return items;
  }, [
    currentSite,
    onGenerateArtifact,
    onNewSite,
    onOpenConnectionInspector,
    onOpenSiteSettings,
    onRefreshSiteStatus,
    t,
  ]);

  const filteredActions = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return quickActions;
    return quickActions.filter(
      (action) =>
        action.label.toLowerCase().includes(q) || action.keywords.some((kw) => kw.includes(q))
    );
  }, [quickActions, query]);

  const filteredGroups = useMemo(
    () => filterQuickGroups(groups, defaultGroupLabel, query),
    [groups, defaultGroupLabel, query]
  );

  const navItems = useMemo<Array<{ id: HubTab; label: string; icon: typeof Home01Icon }>>(
    () => [
      { id: 'home', label: t('nav.home'), icon: Home01Icon },
      { id: 'generator', label: t('nav.generator'), icon: TestTube01Icon },
      { id: 'traffic-profiles', label: t('nav.traffic_profiles'), icon: VenetianMaskIcon },
      { id: 'tunnel-proxies', label: t('nav.tunnel_proxies'), icon: Route01Icon },
      { id: 'mcp', label: t('nav.mcp'), icon: McpServerIcon },
      { id: 'local', label: t('nav.local_data'), icon: Audit02Icon },
      { id: 'settings', label: t('nav.settings'), icon: Settings01Icon },
    ],
    [t]
  );

  const filteredNav = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return navItems;
    return navItems.filter((n) => n.label.toLowerCase().includes(q));
  }, [navItems, query]);

  const selectCurrentSiteTool = (tab: SiteTab) => {
    onOpenChange(false);
    if (onSelectCurrentSiteTab) {
      onSelectCurrentSiteTab(tab);
    } else if (currentSite) {
      onEnterSite(currentSite, tab);
    }
  };

  const runAction = (action: QuickActionItem) => {
    onOpenChange(false);
    action.run();
  };

  const selectSite = (site: Site, tab?: SiteTab) => {
    onOpenChange(false);
    onEnterSite(site, tab);
  };

  const selectGroup = (groupId: string) => {
    onOpenChange(false);
    onSelectGroup(groupId);
  };

  const selectNav = (tab: HubTab) => {
    onOpenChange(false);
    onSwitchHubTab(tab);
  };

  const flatActions: Array<{ key: string; site?: Site; run: () => void }> = [
    ...currentSiteTools.map((tool) => ({
      key: `current-tool:${tool.tab}`,
      run: () => selectCurrentSiteTool(tool.tab),
    })),
    ...filteredActions.map((action) => ({
      key: `action:${action.id}`,
      run: () => runAction(action),
    })),
    ...filteredSites.map((st) => ({ key: `site:${st.id}`, site: st, run: () => selectSite(st) })),
    ...filteredGroups.map((g) => ({ key: `group:${g.id}`, run: () => selectGroup(g.id) })),
    ...filteredNav.map((item) => ({ key: `nav:${item.id}`, run: () => selectNav(item.id) })),
  ];

  const safeActiveIndex =
    flatActions.length > 0 ? Math.min(activeIndex, flatActions.length - 1) : 0;
  const activeEntry = flatActions[safeActiveIndex];
  const activeKey = activeEntry?.key ?? '';
  const activeSite = activeEntry?.site;
  const activeSiteTools = activeSite ? (allSiteToolsById.get(activeSite.id) ?? []) : [];
  const activeSubToolIndex = activeSubToolState.key === activeKey ? activeSubToolState.index : -1;

  useEffect(() => {
    if (!open || !activeKey || !listRef.current) return;
    const activeEl = listRef.current.querySelector<HTMLElement>('[data-quick-active="true"]');
    activeEl?.scrollIntoView({ block: 'nearest' });
  }, [open, activeKey]);

  function handleInputKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.nativeEvent.isComposing || e.key === 'Process') return;
    if (flatActions.length === 0) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveSubToolState({ key: '', index: -1 });
      setActiveIndex((safeActiveIndex + 1) % flatActions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveSubToolState({ key: '', index: -1 });
      setActiveIndex((safeActiveIndex - 1 + flatActions.length) % flatActions.length);
    } else if (e.key === 'ArrowRight' && activeSite && activeSiteTools.length > 0) {
      const caretAtEnd =
        e.currentTarget.selectionStart === query.length &&
        e.currentTarget.selectionEnd === query.length;
      if (activeSubToolIndex >= 0 || caretAtEnd) {
        e.preventDefault();
        setActiveSubToolState((prev) => {
          const current = prev.key === activeKey ? prev.index : -1;
          return {
            key: activeKey,
            index: current < activeSiteTools.length - 1 ? current + 1 : 0,
          };
        });
      }
    } else if (e.key === 'ArrowLeft' && activeSite && activeSubToolIndex >= 0) {
      e.preventDefault();
      setActiveSubToolState((prev) => {
        const current = prev.key === activeKey ? prev.index : -1;
        return {
          key: activeKey,
          index: current <= 0 ? -1 : current - 1,
        };
      });
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (activeSite && activeSubToolIndex >= 0 && activeSiteTools[activeSubToolIndex]) {
        selectSite(activeSite, activeSiteTools[activeSubToolIndex].tab);
      } else {
        flatActions[safeActiveIndex]?.run();
      }
    }
  }

  function handleSubToolStripKeyDown(e: React.KeyboardEvent<HTMLButtonElement>) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    const strip = e.currentTarget.closest('[data-quick-subtools="true"]');
    if (!strip) return;
    const buttons = Array.from(strip.querySelectorAll<HTMLButtonElement>('button'));
    const idx = buttons.indexOf(e.currentTarget);
    if (idx < 0 || buttons.length === 0) return;
    e.preventDefault();
    const nextIdx =
      e.key === 'ArrowRight'
        ? (idx + 1) % buttons.length
        : (idx - 1 + buttons.length) % buttons.length;
    buttons[nextIdx]?.focus();
  }

  const renderTrailingIndicator = (isActive: boolean) =>
    isActive ? (
      <span aria-hidden="true" className="shrink-0 font-mono text-xs text-muted-foreground">
        ↵
      </span>
    ) : (
      <HugeiconsIcon
        icon={ArrowUpRight01Icon}
        strokeWidth={2}
        className="size-4 shrink-0 text-muted-foreground"
      />
    );

  const currentSiteHeading = currentSite ? t('quick.current_site', { name: currentSite.name }) : '';

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        scrollable={false}
        initialFocus={searchInputRef}
        className="gap-3 sm:max-w-lg"
        data-testid="quick-switcher-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('quick.title')}</DialogTitle>
        </DialogHeader>

        <InputGroup size="sm">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            ref={searchInputRef}
            aria-label={t('quick.placeholder')}
            placeholder={t('quick.placeholder')}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
              setActiveSubToolState({ key: '', index: -1 });
            }}
            onKeyDown={handleInputKeyDown}
            data-testid="quick-switcher-input"
          />
        </InputGroup>

        <ScrollArea
          className="max-h-96"
          viewportRef={listRef}
          viewportClassName="flex flex-col gap-4 pr-4"
          viewportProps={{ id: 'quick-switcher-listbox' }}
          groupSelector="[data-scroll-group]"
        >
          {currentSite && currentSiteTools.length > 0 && (
            <div
              role="group"
              aria-labelledby="quick-switcher-group-current-site"
              data-scroll-group={currentSiteHeading}
              data-testid="quick-switcher-current-site-section"
              className="flex flex-col gap-1"
            >
              <div
                id="quick-switcher-group-current-site"
                className="px-2 pb-1 text-xs font-medium text-muted-foreground"
              >
                {currentSiteHeading}
              </div>
              {currentSiteTools.map((tool) => {
                const itemKey = `current-tool:${tool.tab}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={tool.tab}
                    id={`quick-switcher-option-${itemKey}`}
                    data-quick-active={isActive ? 'true' : undefined}
                    data-testid={`quick-current-tool-${tool.tab}`}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => selectCurrentSiteTool(tool.tab)}
                  >
                    <span className="flex min-w-0 flex-1 items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={tool.icon}
                        strokeWidth={2}
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 truncate">{tool.label}</span>
                    </span>
                    {renderTrailingIndicator(isActive)}
                  </button>
                );
              })}
            </div>
          )}

          {filteredActions.length > 0 && (
            <div
              role="group"
              aria-labelledby="quick-switcher-group-actions"
              data-scroll-group={t('quick.actions')}
              data-testid="quick-switcher-actions-section"
              className="flex flex-col gap-1"
            >
              <div
                id="quick-switcher-group-actions"
                className="px-2 pb-1 text-xs font-medium text-muted-foreground"
              >
                {t('quick.actions')}
              </div>
              {filteredActions.map((action) => {
                const itemKey = `action:${action.id}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={action.id}
                    id={`quick-switcher-option-${itemKey}`}
                    data-quick-active={isActive ? 'true' : undefined}
                    data-testid={`quick-action-${action.id}`}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => runAction(action)}
                  >
                    <span className="flex min-w-0 flex-1 items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={action.icon}
                        strokeWidth={2}
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 truncate">{action.label}</span>
                    </span>
                    {renderTrailingIndicator(isActive)}
                  </button>
                );
              })}
            </div>
          )}

          {filteredSites.length > 0 && (
            <div
              role="group"
              aria-labelledby="quick-switcher-group-sites"
              data-scroll-group={t('nav.sites')}
              className="flex flex-col gap-1"
            >
              <TooltipGroup side="top" sideOffset={4} className="flex flex-col gap-1">
                <div
                  id="quick-switcher-group-sites"
                  className="px-2 pb-1 text-xs font-medium text-muted-foreground"
                >
                  {t('nav.sites')}
                </div>
                {filteredSites.map((st) => {
                  const isOpen = openSiteIds.has(st.id);
                  const tools = allSiteToolsById.get(st.id) ?? [];
                  const groupLabel =
                    groupPathById.get(st.group_id) ||
                    (st.group_id === DEFAULT_GROUP_ID ? defaultGroupLabel : st.group_name);
                  const itemKey = `site:${st.id}`;
                  const isActive = activeKey === itemKey;
                  return (
                    <div
                      key={st.id}
                      id={`quick-switcher-option-${itemKey}`}
                      role="group"
                      aria-label={st.name}
                      data-quick-active={isActive ? 'true' : undefined}
                      className={cn(
                        'flex min-w-0 flex-col gap-2 rounded-md px-2 py-2 transition-colors hover:bg-muted/60',
                        isActive && 'bg-muted/80'
                      )}
                    >
                      <button
                        type="button"
                        className="flex w-full min-w-0 flex-col items-start overflow-hidden text-left"
                        onClick={() => selectSite(st)}
                      >
                        <div className="flex w-full min-w-0 items-center justify-between gap-2">
                          <div className="flex min-w-0 flex-1 items-center gap-2">
                            {isOpen && (
                              <span
                                aria-hidden="true"
                                className="size-2 shrink-0 rounded-full bg-primary"
                              />
                            )}
                            <span className="min-w-0 truncate font-medium text-foreground">
                              {st.name}
                            </span>
                            <span className="max-w-36 shrink-0 truncate text-2xs text-muted-foreground">
                              {getRuntimeMeta(st.runtime, t).label}
                              {groupLabel ? ` · ${groupLabel}` : ''}
                            </span>
                          </div>
                          {renderTrailingIndicator(isActive)}
                        </div>
                        <span className="w-full min-w-0 truncate font-mono text-2xs text-muted-foreground">
                          {st.endpoint || st.id}
                        </span>
                      </button>

                      <TooltipGroupStrip
                        data-quick-subtools="true"
                        className="flex flex-wrap items-center gap-1"
                      >
                        {tools.map((tool, toolIdx) => {
                          const isSubToolActive = isActive && activeSubToolIndex === toolIdx;
                          return (
                            <TooltipLabel key={tool.tab} content={tool.openLabel}>
                              <button
                                type="button"
                                aria-label={tool.openLabel}
                                data-testid={tool.testId}
                                data-quick-subtool-active={isSubToolActive ? 'true' : undefined}
                                className={cn(
                                  'inline-flex size-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-background hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                                  isSubToolActive &&
                                    'bg-primary/15 text-primary ring-1 ring-primary/40'
                                )}
                                onClick={() => selectSite(st, tool.tab)}
                                onKeyDown={handleSubToolStripKeyDown}
                              >
                                <HugeiconsIcon
                                  icon={tool.icon}
                                  strokeWidth={2}
                                  className="size-4"
                                />
                              </button>
                            </TooltipLabel>
                          );
                        })}
                      </TooltipGroupStrip>
                    </div>
                  );
                })}
              </TooltipGroup>
            </div>
          )}

          {filteredGroups.length > 0 && (
            <div
              role="group"
              aria-labelledby="quick-switcher-group-groups"
              data-scroll-group={t('nav.groups')}
              data-testid="quick-switcher-groups-section"
              className="flex flex-col gap-1"
            >
              <div
                id="quick-switcher-group-groups"
                className="px-2 pb-1 text-xs font-medium text-muted-foreground"
              >
                {t('nav.groups')}
              </div>
              {filteredGroups.map((g) => {
                const itemKey = `group:${g.id}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={g.id}
                    id={`quick-switcher-option-${itemKey}`}
                    data-quick-active={isActive ? 'true' : undefined}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => selectGroup(g.id)}
                  >
                    <span className="flex min-w-0 flex-1 items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={Folder01Icon}
                        strokeWidth={2}
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 truncate">{g.pathLabel}</span>
                    </span>
                    {renderTrailingIndicator(isActive)}
                  </button>
                );
              })}
            </div>
          )}

          {filteredNav.length > 0 && (
            <div
              role="group"
              aria-labelledby="quick-switcher-group-views"
              data-scroll-group={t('nav.views')}
              className="flex flex-col gap-1"
            >
              <div
                id="quick-switcher-group-views"
                className="px-2 pb-1 text-xs font-medium text-muted-foreground"
              >
                {t('nav.views')}
              </div>
              {filteredNav.map((item) => {
                const itemKey = `nav:${item.id}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={item.id}
                    id={`quick-switcher-option-${itemKey}`}
                    data-quick-active={isActive ? 'true' : undefined}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => selectNav(item.id)}
                  >
                    <span className="flex min-w-0 flex-1 items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={item.icon}
                        strokeWidth={2}
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 truncate">{item.label}</span>
                    </span>
                    {renderTrailingIndicator(isActive)}
                  </button>
                );
              })}
            </div>
          )}

          {currentSiteTools.length === 0 &&
            filteredActions.length === 0 &&
            filteredSites.length === 0 &&
            filteredGroups.length === 0 &&
            filteredNav.length === 0 && (
              <EmptyState
                size="menu"
                announce
                title={t('quick.no_matches', { query })}
                className="px-3 py-2"
              />
            )}
        </ScrollArea>

        <div className="-mx-4 -mb-4 flex items-center gap-4 border-t border-border/60 bg-muted/30 px-4 py-2 text-2xs text-muted-foreground">
          <span>
            <strong className="font-medium text-foreground/80">{t('quick.hint_up_down')}</strong>{' '}
            {t('quick.hint_navigate')}
          </span>
          <span>
            <strong className="font-medium text-foreground/80">{t('quick.hint_enter')}</strong>{' '}
            {t('quick.hint_open')}
          </span>
          <span>
            <strong className="font-medium text-foreground/80">{t('quick.hint_esc')}</strong>{' '}
            {t('quick.hint_close')}
          </span>
        </div>
      </DialogContent>
    </Dialog>
  );
};
