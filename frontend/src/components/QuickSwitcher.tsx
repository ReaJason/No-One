import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  ArrowUpRight01Icon,
  Audit02Icon,
  CommandLineIcon,
  Database02Icon,
  Folder01Icon,
  Home01Icon,
  McpServerIcon,
  PuzzleIcon,
  Radar01Icon,
  Route01Icon,
  Search01Icon,
  Settings01Icon,
  TestTube01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';

import type { HubTab } from '@/lib/hubRoute';
import { EmptyState } from '@/components/empty/EmptyState';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { buildGroupPathMap, flattenGroupOptions } from '@/lib/siteGroups';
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
}

interface SiteQuickTool {
  tab: SiteTab;
  label: string;
  icon: typeof Activity01Icon;
  testId?: string;
}

function buildSiteQuickTools(st: Site, t: TranslateFn): SiteQuickTool[] {
  const canFiles =
    !st.archived_at &&
    Boolean(st.endpoint) &&
    st.credential_bound &&
    st.status !== 'pending_deploy';
  const tools: SiteQuickTool[] = [
    { tab: 'diagnostics', label: t('quick.open_diagnostics'), icon: Activity01Icon },
  ];
  if (canFiles && st.runtime !== 'asp') {
    tools.push(
      { tab: 'files', label: t('quick.open_files'), icon: Folder01Icon },
      { tab: 'terminal', label: t('quick.open_terminal'), icon: CommandLineIcon }
    );
  }
  if (canFiles) {
    tools.push(
      {
        tab: 'recon',
        label: t('quick.open_recon'),
        icon: Radar01Icon,
        testId: `quick-open-recon-${st.id}`,
      },
      {
        tab: 'database',
        label: t('quick.open_database'),
        icon: Database02Icon,
        testId: `quick-open-db-${st.id}`,
      },
      { tab: 'plugins', label: t('quick.open_plugins'), icon: PuzzleIcon }
    );
  }
  return tools;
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
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [activeSubToolIndex, setActiveSubToolIndex] = useState(-1);
  const listRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
      setActiveSubToolIndex(-1);
    }
  }, [open]);

  useEffect(() => {
    setActiveIndex(0);
    setActiveSubToolIndex(-1);
  }, [query]);

  const groupPathById = useMemo(
    () => buildGroupPathMap(groups, defaultGroupLabel),
    [groups, defaultGroupLabel]
  );

  const filteredSites = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return sites;
    return sites.filter((s) => {
      const gPath = (
        groupPathById.get(s.group_id) ||
        (s.group_id === DEFAULT_GROUP_ID ? defaultGroupLabel : s.group_name) ||
        ''
      ).toLowerCase();
      return (
        s.name.toLowerCase().includes(q) ||
        s.id.toLowerCase().includes(q) ||
        s.runtime.toLowerCase().includes(q) ||
        gPath.includes(q) ||
        (s.endpoint || '').toLowerCase().includes(q)
      );
    });
  }, [sites, query, groupPathById, defaultGroupLabel]);

  const filteredGroups = useMemo(() => {
    const allOpts = flattenGroupOptions(groups, {
      includeDefault: true,
      defaultLabel: defaultGroupLabel,
    });
    const q = query.trim().toLowerCase();
    if (!q) return allOpts.length > 1 ? allOpts : [];
    return allOpts.filter((g) => g.pathLabel.toLowerCase().includes(q));
  }, [groups, query, defaultGroupLabel]);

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

  const siteToolsById = useMemo(() => {
    const map = new Map<string, SiteQuickTool[]>();
    for (const st of filteredSites) {
      map.set(st.id, buildSiteQuickTools(st, t));
    }
    return map;
  }, [filteredSites, t]);

  const flatActions: Array<{ key: string; site?: Site; run: () => void }> = [
    ...filteredSites.map((st) => ({ key: `site:${st.id}`, site: st, run: () => selectSite(st) })),
    ...filteredGroups.map((g) => ({ key: `group:${g.id}`, run: () => selectGroup(g.id) })),
    ...filteredNav.map((item) => ({ key: `nav:${item.id}`, run: () => selectNav(item.id) })),
  ];

  const safeActiveIndex =
    flatActions.length > 0 ? Math.min(activeIndex, flatActions.length - 1) : 0;
  const activeEntry = flatActions[safeActiveIndex];
  const activeKey = activeEntry?.key ?? '';
  const activeSite = activeEntry?.site;
  const activeSiteTools = activeSite ? (siteToolsById.get(activeSite.id) ?? []) : [];

  useEffect(() => {
    setActiveSubToolIndex(-1);
  }, [activeKey]);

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
      setActiveSubToolIndex(-1);
      setActiveIndex((safeActiveIndex + 1) % flatActions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveSubToolIndex(-1);
      setActiveIndex((safeActiveIndex - 1 + flatActions.length) % flatActions.length);
    } else if (e.key === 'ArrowRight' && activeSite && activeSiteTools.length > 0) {
      const caretAtEnd =
        e.currentTarget.selectionStart === query.length &&
        e.currentTarget.selectionEnd === query.length;
      if (activeSubToolIndex >= 0 || caretAtEnd) {
        e.preventDefault();
        setActiveSubToolIndex((prev) => (prev < activeSiteTools.length - 1 ? prev + 1 : 0));
      }
    } else if (e.key === 'ArrowLeft' && activeSite && activeSubToolIndex >= 0) {
      e.preventDefault();
      setActiveSubToolIndex((prev) => (prev <= 0 ? -1 : prev - 1));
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

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent scrollable={false} className="sm:max-w-lg" data-testid="quick-switcher-modal">
        <DialogHeader>
          <DialogTitle>{t('quick.title')}</DialogTitle>
        </DialogHeader>

        <InputGroup size="sm">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            autoFocus
            aria-label={t('quick.placeholder')}
            placeholder={t('quick.placeholder')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={handleInputKeyDown}
            data-testid="quick-switcher-input"
          />
        </InputGroup>

        <ScrollArea
          className="max-h-80"
          viewportRef={listRef}
          viewportClassName="flex flex-col gap-4 pr-4"
          viewportProps={{ id: 'quick-switcher-listbox' }}
          groupSelector="[data-scroll-group]"
        >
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
                  const tools = siteToolsById.get(st.id) ?? [];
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
                        'flex min-w-0 items-center justify-between gap-2 rounded-md px-2 py-2 transition-colors hover:bg-muted/60',
                        isActive && 'bg-muted/80'
                      )}
                    >
                      <button
                        type="button"
                        className="flex min-w-0 flex-1 flex-col items-start overflow-hidden text-left"
                        onClick={() => selectSite(st)}
                      >
                        <div className="flex w-full min-w-0 items-center gap-2">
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
                        <span className="w-full min-w-0 truncate font-mono text-2xs text-muted-foreground">
                          {st.endpoint || st.id}
                        </span>
                      </button>

                      <TooltipGroupStrip
                        data-quick-subtools="true"
                        className="flex shrink-0 items-center gap-1"
                      >
                        {tools.map((tool, toolIdx) => {
                          const isSubToolActive = isActive && activeSubToolIndex === toolIdx;
                          return (
                            <TooltipLabel key={tool.tab} content={tool.label}>
                              <button
                                type="button"
                                aria-label={tool.label}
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
                    <HugeiconsIcon
                      icon={ArrowUpRight01Icon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-muted-foreground"
                    />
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
                    <HugeiconsIcon
                      icon={ArrowUpRight01Icon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-muted-foreground"
                    />
                  </button>
                );
              })}
            </div>
          )}

          {filteredSites.length === 0 &&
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
      </DialogContent>
    </Dialog>
  );
};
