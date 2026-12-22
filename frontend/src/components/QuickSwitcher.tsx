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

import type { HubTab } from '@/App';
import { EmptyState } from '@/components/empty/EmptyState';
import { useI18n } from '@/lib/i18n';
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
  const listRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
    }
  }, [open]);

  useEffect(() => {
    setActiveIndex(0);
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

  const flatActions: Array<{ key: string; run: () => void }> = [
    ...filteredSites.map((st) => ({ key: `site:${st.id}`, run: () => selectSite(st) })),
    ...filteredGroups.map((g) => ({ key: `group:${g.id}`, run: () => selectGroup(g.id) })),
    ...filteredNav.map((item) => ({ key: `nav:${item.id}`, run: () => selectNav(item.id) })),
  ];

  const safeActiveIndex =
    flatActions.length > 0 ? Math.min(activeIndex, flatActions.length - 1) : 0;
  const activeKey = flatActions[safeActiveIndex]?.key ?? '';
  const activeOptionId = activeKey ? `quick-switcher-option-${activeKey}` : undefined;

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
      setActiveIndex((safeActiveIndex + 1) % flatActions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((safeActiveIndex - 1 + flatActions.length) % flatActions.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      flatActions[safeActiveIndex]?.run();
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg" data-testid="quick-switcher-modal">
        <DialogHeader>
          <DialogTitle>{t('quick.title')}</DialogTitle>
        </DialogHeader>

        <InputGroup size="sm">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            autoFocus
            role="combobox"
            aria-autocomplete="list"
            aria-expanded={open}
            aria-controls="quick-switcher-listbox"
            aria-activedescendant={activeOptionId}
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
          viewportProps={{ id: 'quick-switcher-listbox', role: 'listbox' }}
          groupSelector="[data-scroll-group]"
        >
          {filteredSites.length > 0 && (
            <div data-scroll-group={t('nav.sites')} className="flex flex-col gap-1">
              <TooltipGroup side="top" sideOffset={4} className="flex flex-col gap-1">
                <div className="px-2 pb-1 text-xs font-medium text-muted-foreground">
                  {t('nav.sites')}
                </div>
                {filteredSites.map((st) => {
                  const isOpen = openSiteIds.has(st.id);
                  const canFiles =
                    !st.archived_at &&
                    Boolean(st.endpoint) &&
                    st.credential_bound &&
                    st.status !== 'pending_deploy';
                  const groupLabel =
                    groupPathById.get(st.group_id) ||
                    (st.group_id === DEFAULT_GROUP_ID ? defaultGroupLabel : st.group_name);
                  const itemKey = `site:${st.id}`;
                  const isActive = activeKey === itemKey;
                  return (
                    <div
                      key={st.id}
                      id={`quick-switcher-option-${itemKey}`}
                      role="option"
                      aria-selected={isActive}
                      data-quick-active={isActive ? 'true' : undefined}
                      className={cn(
                        'flex items-center justify-between gap-2 rounded-md px-2 py-2 transition-colors hover:bg-muted/60',
                        isActive && 'bg-muted/80'
                      )}
                    >
                      <button
                        type="button"
                        className="flex min-w-0 flex-1 flex-col items-start text-left"
                        onClick={() => selectSite(st)}
                      >
                        <div className="flex items-center gap-2">
                          {isOpen && (
                            <span
                              aria-hidden="true"
                              className="size-1.5 shrink-0 rounded-full bg-primary"
                            />
                          )}
                          <span className="truncate font-medium text-foreground">{st.name}</span>
                          <span className="text-[11px] text-muted-foreground">
                            {getRuntimeMeta(st.runtime, t).label}
                            {groupLabel ? ` · ${groupLabel}` : ''}
                          </span>
                        </div>
                        <span className="max-w-full truncate font-mono text-[11px] text-muted-foreground">
                          {st.endpoint || st.id}
                        </span>
                      </button>

                      <TooltipGroupStrip className="flex shrink-0 items-center gap-1">
                        <TooltipLabel content={t('quick.open_diagnostics')}>
                          <button
                            type="button"
                            aria-label={t('quick.open_diagnostics')}
                            className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                            onClick={() => selectSite(st, 'diagnostics')}
                          >
                            <HugeiconsIcon
                              icon={Activity01Icon}
                              strokeWidth={2}
                              className="size-3.5"
                            />
                          </button>
                        </TooltipLabel>
                        {canFiles && st.runtime !== 'asp' && (
                          <>
                            <TooltipLabel content={t('quick.open_files')}>
                              <button
                                type="button"
                                aria-label={t('quick.open_files')}
                                className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                                onClick={() => selectSite(st, 'files')}
                              >
                                <HugeiconsIcon
                                  icon={Folder01Icon}
                                  strokeWidth={2}
                                  className="size-3.5"
                                />
                              </button>
                            </TooltipLabel>
                            <TooltipLabel content={t('quick.open_terminal')}>
                              <button
                                type="button"
                                aria-label={t('quick.open_terminal')}
                                className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                                onClick={() => selectSite(st, 'terminal')}
                              >
                                <HugeiconsIcon
                                  icon={CommandLineIcon}
                                  strokeWidth={2}
                                  className="size-3.5"
                                />
                              </button>
                            </TooltipLabel>
                          </>
                        )}
                        {canFiles && (
                          <>
                            <TooltipLabel content={t('quick.open_recon')}>
                              <button
                                type="button"
                                aria-label={t('quick.open_recon')}
                                data-testid={`quick-open-recon-${st.id}`}
                                className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                                onClick={() => selectSite(st, 'recon')}
                              >
                                <HugeiconsIcon
                                  icon={Radar01Icon}
                                  strokeWidth={2}
                                  className="size-3.5"
                                />
                              </button>
                            </TooltipLabel>
                            <TooltipLabel content={t('quick.open_database')}>
                              <button
                                type="button"
                                aria-label={t('quick.open_database')}
                                data-testid={`quick-open-db-${st.id}`}
                                className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                                onClick={() => selectSite(st, 'database')}
                              >
                                <HugeiconsIcon
                                  icon={Database02Icon}
                                  strokeWidth={2}
                                  className="size-3.5"
                                />
                              </button>
                            </TooltipLabel>
                            <TooltipLabel content={t('quick.open_plugins')}>
                              <button
                                type="button"
                                aria-label={t('quick.open_plugins')}
                                className="inline-flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground"
                                onClick={() => selectSite(st, 'plugins')}
                              >
                                <HugeiconsIcon
                                  icon={PuzzleIcon}
                                  strokeWidth={2}
                                  className="size-3.5"
                                />
                              </button>
                            </TooltipLabel>
                          </>
                        )}
                      </TooltipGroupStrip>
                    </div>
                  );
                })}
              </TooltipGroup>
            </div>
          )}

          {filteredGroups.length > 0 && (
            <div data-scroll-group={t('nav.groups')} className="flex flex-col gap-1">
              <div className="px-2 pb-1 text-xs font-medium text-muted-foreground">
                {t('nav.groups')}
              </div>
              {filteredGroups.map((g) => {
                const itemKey = `group:${g.id}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={g.id}
                    id={`quick-switcher-option-${itemKey}`}
                    role="option"
                    aria-selected={isActive}
                    data-quick-active={isActive ? 'true' : undefined}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => selectGroup(g.id)}
                  >
                    <span className="flex min-w-0 items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={Folder01Icon}
                        strokeWidth={2}
                        className="size-3.5 shrink-0 text-muted-foreground"
                      />
                      <span className="truncate">{g.pathLabel}</span>
                    </span>
                    <HugeiconsIcon
                      icon={ArrowUpRight01Icon}
                      strokeWidth={2}
                      className="size-3.5 shrink-0 text-muted-foreground"
                    />
                  </button>
                );
              })}
            </div>
          )}

          {filteredNav.length > 0 && (
            <div data-scroll-group={t('nav.views')} className="flex flex-col gap-1">
              <div className="px-2 pb-1 text-xs font-medium text-muted-foreground">
                {t('nav.views')}
              </div>
              {filteredNav.map((item) => {
                const itemKey = `nav:${item.id}`;
                const isActive = activeKey === itemKey;
                return (
                  <button
                    key={item.id}
                    id={`quick-switcher-option-${itemKey}`}
                    role="option"
                    aria-selected={isActive}
                    data-quick-active={isActive ? 'true' : undefined}
                    type="button"
                    className={cn(
                      'flex items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors hover:bg-muted/60',
                      isActive && 'bg-muted/80'
                    )}
                    onClick={() => selectNav(item.id)}
                  >
                    <span className="flex items-center gap-2 font-medium text-foreground">
                      <HugeiconsIcon
                        icon={item.icon}
                        strokeWidth={2}
                        className="size-3.5 text-muted-foreground"
                      />
                      {item.label}
                    </span>
                    <HugeiconsIcon
                      icon={ArrowUpRight01Icon}
                      strokeWidth={2}
                      className="size-3.5 text-muted-foreground"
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
