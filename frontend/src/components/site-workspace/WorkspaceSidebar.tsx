import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  AppWindowIcon,
  BinocularsIcon,
  CodeIcon,
  CommandLineIcon,
  CpuIcon,
  Database01Icon,
  Database02Icon,
  Folder01Icon,
  Globe02Icon,
  PuzzleIcon,
  Radar01Icon,
} from '@hugeicons/core-free-icons';

import { FilesNavTransferBadge } from '@/components/FilesNavTransferBadge';
import {
  getWorkspaceTabShortcutNumber,
  renderShortcutKeys,
  renderShortcutTooltip,
} from '@/components/site-workspace/workspaceHelpers';
import { renderStatusBadge } from '@/components/sites/siteBadges';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
} from '@/components/ui/sidebar';
import { TruncatedTooltip } from '@/components/ui/tooltip';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { focusControlHubWindow } from '@/lib/windowSync';
import type { FileManagerSubView, Site, SiteCacheSummary, SiteTab } from '@/types';

interface WorkspaceSidebarProps {
  siteId: string;
  site: Site | null;
  loading: boolean;
  desktopMode: boolean | undefined;
  tab: SiteTab;
  cachedMode: boolean;
  gateActive: boolean;
  filesEnabled: boolean;
  filesTooltip: string;
  liveToolsEnabled: boolean;
  terminalEnabled: boolean;
  shortcutPeekVisible: boolean;
  modKeyLabel: string;
  ariaModKey: string;
  cacheSummary: SiteCacheSummary | null;
  cachedFilesTotalCount: number;
  transfers: SiteTransfersController;
  onSwitchTab: (next: SiteTab, fromUser?: boolean, nextFilesView?: FileManagerSubView) => void;
  onFilesSubViewChange: (nextView: FileManagerSubView) => void;
}

export const WorkspaceSidebar: React.FC<WorkspaceSidebarProps> = ({
  siteId,
  site,
  loading,
  desktopMode,
  tab,
  cachedMode,
  gateActive,
  filesEnabled,
  filesTooltip,
  liveToolsEnabled,
  terminalEnabled,
  shortcutPeekVisible,
  modKeyLabel,
  ariaModKey,
  cacheSummary,
  cachedFilesTotalCount,
  transfers,
  onSwitchTab,
  onFilesSubViewChange,
}) => {
  const { t } = useI18n();

  const renderSidebarKbd = (shortcut: string, show: boolean) => {
    if (!show || !shortcutPeekVisible) return null;
    return (
      <kbd
        aria-hidden="true"
        className="ml-auto hidden h-4 items-center rounded-sm border border-sidebar-border/80 bg-sidebar-accent/60 px-1 font-mono text-3xs font-normal leading-none text-sidebar-muted sm:inline-flex"
      >
        {renderShortcutKeys(shortcut)}
      </kbd>
    );
  };

  const showDiagCountBadge = Boolean(site && site.snapshot_count > 0 && !shortcutPeekVisible);
  const showTerminalBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.cmd_history ?? 0) > 0;
  const showPortScanBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.port_scans ?? 0) > 0;
  const showProcNetBadge = !shortcutPeekVisible && cachedMode && (cacheSummary?.proc_net ?? 0) > 0;
  const showRepeaterBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.http_repeater ?? 0) > 0;
  const containerCacheCount =
    site?.runtime === 'dotnet'
      ? (cacheSummary?.dotnet_container ?? 0)
      : (cacheSummary?.java_container ?? 0);
  const showContainerBadge = !shortcutPeekVisible && cachedMode && containerCacheCount > 0;
  const showDotNetExecBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.dotnet_exec ?? 0) > 0;
  const showJavaExecBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.java_exec ?? 0) > 0;
  const showJavaInspectorBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.java_inspector ?? 0) > 0;
  const pluginsBadgeCount =
    (cacheSummary?.plugin_actions ?? 0) > 0 ? (cacheSummary?.plugin_actions ?? 0) : 1;
  const showPluginsBadge =
    !shortcutPeekVisible &&
    cachedMode &&
    ((cacheSummary?.plugin_actions ?? 0) > 0 || Boolean(cacheSummary?.plugins_snapshot));
  const databaseBadgeCount = cacheSummary?.database_history ?? 0;
  const showDatabaseBadge = !shortcutPeekVisible && cachedMode && databaseBadgeCount > 0;

  return (
    <Sidebar collapsible="offcanvas">
      <SidebarHeader className="window-drag h-10 justify-center py-0">
        {!desktopMode && (
          <div className="flex items-center px-2">
            <span className="truncate font-heading text-xs font-semibold text-sidebar-foreground/80">
              NoOne
            </span>
          </div>
        )}
      </SidebarHeader>

      <SidebarContent>
        <div className="px-4 pb-2 pt-1">
          <div className="flex flex-col gap-1">
            <TruncatedTooltip
              className="font-heading text-sm font-semibold tracking-tight text-sidebar-foreground"
              content={site?.name || siteId}
              side="right"
              data-testid="site-window-name"
            >
              {site ? site.name : loading ? t('common.loading') : t('nav.site')}
            </TruncatedTooltip>
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span
                className="truncate font-mono text-2xs text-sidebar-muted"
                data-testid="site-window-runtime"
              >
                {site ? getRuntimeMeta(site.runtime, t).label : siteId}
              </span>
              {site &&
                renderStatusBadge(site, t, {
                  cachedMode,
                  testId: 'site-window-status',
                  className: 'gap-1 text-2xs',
                })}
            </div>
          </div>
        </div>

        <SidebarGroup data-scroll-group={t('nav.site_core')} data-testid="site-nav-group-core">
          <SidebarGroupLabel>{t('nav.site_core')}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'diagnostics'}
                  aria-current={!gateActive && tab === 'diagnostics' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+1`}
                  disabled={!site || gateActive}
                  tooltip={
                    gateActive
                      ? t('ws.gate_nav_disabled_hint')
                      : {
                          children: renderShortcutTooltip(t('nav.diagnostics'), `${modKeyLabel}1`),
                        }
                  }
                  data-testid="site-nav-diagnostics"
                  onClick={() => onSwitchTab('diagnostics')}
                >
                  <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
                  <span>{t('nav.diagnostics')}</span>
                  {renderSidebarKbd(
                    `${modKeyLabel}1`,
                    Boolean(site && !gateActive && !showDiagCountBadge)
                  )}
                </SidebarMenuButton>
                {showDiagCountBadge && site && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_diag_count', { count: site.snapshot_count })}
                    data-testid="site-nav-diag-count"
                  >
                    {site.snapshot_count}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'files'}
                  aria-current={!gateActive && tab === 'files' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+2`}
                  disabled={!filesEnabled}
                  tooltip={
                    filesEnabled
                      ? { children: renderShortcutTooltip(filesTooltip, `${modKeyLabel}2`) }
                      : filesTooltip
                  }
                  data-testid="site-nav-files"
                  onClick={() => {
                    if (tab === 'files') {
                      onFilesSubViewChange('browser');
                    } else {
                      onSwitchTab('files', true, 'browser');
                    }
                  }}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} />
                  <span>{t('nav.files')}</span>
                  {renderSidebarKbd(`${modKeyLabel}2`, filesEnabled)}
                </SidebarMenuButton>
                {!shortcutPeekVisible &&
                  (cachedMode ? (
                    cachedFilesTotalCount > 0 && (
                      <SidebarMenuBadge
                        aria-label={t('ws.badge_cached_count', {
                          count: cachedFilesTotalCount,
                        })}
                        data-testid="site-nav-files-cache-count"
                      >
                        {cachedFilesTotalCount}
                      </SidebarMenuBadge>
                    )
                  ) : (
                    <FilesNavTransferBadge transfers={transfers} />
                  ))}
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'terminal'}
                  aria-current={!gateActive && tab === 'terminal' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+3`}
                  disabled={!terminalEnabled}
                  tooltip={
                    site?.runtime === 'asp'
                      ? t('term.unsupported')
                      : cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : terminalEnabled
                          ? {
                              children: renderShortcutTooltip(t('nav.terminal'), `${modKeyLabel}3`),
                            }
                          : t('term.offline')
                  }
                  data-testid="site-nav-terminal"
                  onClick={() => onSwitchTab('terminal')}
                >
                  <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} />
                  <span>{t('nav.terminal')}</span>
                  {renderSidebarKbd(`${modKeyLabel}3`, terminalEnabled && !showTerminalBadge)}
                </SidebarMenuButton>
                {showTerminalBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', {
                      count: cacheSummary?.cmd_history ?? 0,
                    })}
                    data-testid="site-nav-terminal-cache-count"
                  >
                    {cacheSummary?.cmd_history}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'database'}
                  aria-current={!gateActive && tab === 'database' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+4`}
                  disabled={!liveToolsEnabled}
                  tooltip={
                    cachedMode
                      ? t('ws.cached_tool_tooltip')
                      : liveToolsEnabled
                        ? {
                            children: renderShortcutTooltip(t('nav.database'), `${modKeyLabel}4`),
                          }
                        : t('db.offline')
                  }
                  data-testid="site-nav-database"
                  onClick={() => onSwitchTab('database')}
                >
                  <HugeiconsIcon icon={Database02Icon} strokeWidth={2} />
                  <span>{t('nav.database')}</span>
                  {renderSidebarKbd(`${modKeyLabel}4`, liveToolsEnabled && !showDatabaseBadge)}
                </SidebarMenuButton>
                {showDatabaseBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', { count: databaseBadgeCount })}
                    data-testid="site-nav-database-cache-count"
                  >
                    {databaseBadgeCount}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>

        <SidebarGroup
          data-scroll-group={t('nav.site_network')}
          data-testid="site-nav-group-network"
        >
          <SidebarGroupLabel>{t('nav.site_network')}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'portscan'}
                  aria-current={!gateActive && tab === 'portscan' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+5`}
                  disabled={!liveToolsEnabled}
                  tooltip={
                    cachedMode
                      ? t('ws.cached_tool_tooltip')
                      : liveToolsEnabled
                        ? {
                            children: renderShortcutTooltip(t('nav.portscan'), `${modKeyLabel}5`),
                          }
                        : t('portscan.offline')
                  }
                  data-testid="site-nav-portscan"
                  onClick={() => onSwitchTab('portscan')}
                >
                  <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} />
                  <span>{t('nav.portscan')}</span>
                  {renderSidebarKbd(`${modKeyLabel}5`, liveToolsEnabled && !showPortScanBadge)}
                </SidebarMenuButton>
                {showPortScanBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', {
                      count: cacheSummary?.port_scans ?? 0,
                    })}
                    data-testid="site-nav-portscan-cache-count"
                  >
                    {cacheSummary?.port_scans}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'procnet'}
                  aria-current={!gateActive && tab === 'procnet' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+6`}
                  disabled={!liveToolsEnabled}
                  tooltip={
                    cachedMode
                      ? t('ws.cached_tool_tooltip')
                      : liveToolsEnabled
                        ? { children: renderShortcutTooltip(t('nav.procnet'), `${modKeyLabel}6`) }
                        : t('procnet.offline')
                  }
                  data-testid="site-nav-procnet"
                  onClick={() => onSwitchTab('procnet')}
                >
                  <HugeiconsIcon icon={CpuIcon} strokeWidth={2} />
                  <span>{t('nav.procnet')}</span>
                  {renderSidebarKbd(`${modKeyLabel}6`, liveToolsEnabled && !showProcNetBadge)}
                </SidebarMenuButton>
                {showProcNetBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', {
                      count: cacheSummary?.proc_net ?? 0,
                    })}
                    data-testid="site-nav-procnet-cache-count"
                  >
                    {cacheSummary?.proc_net}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={!gateActive && tab === 'http_repeater'}
                  aria-current={!gateActive && tab === 'http_repeater' ? 'page' : undefined}
                  aria-keyshortcuts={`${ariaModKey}+7`}
                  disabled={!liveToolsEnabled}
                  tooltip={
                    cachedMode
                      ? t('ws.cached_tool_tooltip')
                      : liveToolsEnabled
                        ? {
                            children: renderShortcutTooltip(
                              t('nav.http_repeater'),
                              `${modKeyLabel}7`
                            ),
                          }
                        : t('repeater.offline')
                  }
                  data-testid="site-nav-http-repeater"
                  onClick={() => onSwitchTab('http_repeater')}
                >
                  <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} />
                  <span>{t('nav.http_repeater')}</span>
                  {renderSidebarKbd(`${modKeyLabel}7`, liveToolsEnabled && !showRepeaterBadge)}
                </SidebarMenuButton>
                {showRepeaterBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', {
                      count: cacheSummary?.http_repeater ?? 0,
                    })}
                    data-testid="site-nav-repeater-cache-count"
                  >
                    {cacheSummary?.http_repeater}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
              <SidebarMenuItem>
                {(() => {
                  const reconShortcutNum = getWorkspaceTabShortcutNumber(site?.runtime, 'recon');
                  const reconShortcutLabel =
                    reconShortcutNum !== null ? `${modKeyLabel}${reconShortcutNum}` : null;
                  return (
                    <SidebarMenuButton
                      isActive={!gateActive && tab === 'recon'}
                      aria-current={!gateActive && tab === 'recon' ? 'page' : undefined}
                      aria-keyshortcuts={
                        reconShortcutNum !== null ? `${ariaModKey}+${reconShortcutNum}` : undefined
                      }
                      disabled={!liveToolsEnabled}
                      tooltip={
                        cachedMode
                          ? t('ws.cached_tool_tooltip')
                          : liveToolsEnabled
                            ? reconShortcutLabel
                              ? {
                                  children: renderShortcutTooltip(
                                    t('nav.recon'),
                                    reconShortcutLabel
                                  ),
                                }
                              : t('nav.recon')
                            : t('recon.offline')
                      }
                      data-testid="site-nav-recon"
                      onClick={() => onSwitchTab('recon')}
                    >
                      <HugeiconsIcon icon={BinocularsIcon} strokeWidth={2} />
                      <span>{t('nav.recon')}</span>
                      {reconShortcutLabel && renderSidebarKbd(reconShortcutLabel, liveToolsEnabled)}
                    </SidebarMenuButton>
                  );
                })()}
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>

        {(site?.runtime === 'java' || site?.runtime === 'dotnet') && (
          <SidebarGroup
            data-scroll-group={t('nav.site_runtime')}
            data-testid="site-nav-group-runtime"
          >
            <SidebarGroupLabel>{t('nav.site_runtime')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  {(() => {
                    const containerShortcutNum = getWorkspaceTabShortcutNumber(
                      site?.runtime,
                      'container'
                    );
                    const containerShortcutLabel =
                      containerShortcutNum !== null
                        ? `${modKeyLabel}${containerShortcutNum}`
                        : null;
                    return (
                      <SidebarMenuButton
                        isActive={!gateActive && tab === 'container'}
                        aria-current={!gateActive && tab === 'container' ? 'page' : undefined}
                        aria-keyshortcuts={
                          containerShortcutNum !== null
                            ? `${ariaModKey}+${containerShortcutNum}`
                            : undefined
                        }
                        disabled={!liveToolsEnabled}
                        tooltip={
                          cachedMode
                            ? t('ws.cached_tool_tooltip')
                            : liveToolsEnabled
                              ? containerShortcutLabel
                                ? {
                                    children: renderShortcutTooltip(
                                      t('nav.container'),
                                      containerShortcutLabel
                                    ),
                                  }
                                : t('nav.container')
                              : site.runtime === 'java'
                                ? t('jc.offline')
                                : t('dc.offline')
                        }
                        data-testid="site-nav-container"
                        onClick={() => onSwitchTab('container')}
                      >
                        <HugeiconsIcon icon={Database01Icon} strokeWidth={2} />
                        <span>{t('nav.container')}</span>
                        {containerShortcutLabel &&
                          renderSidebarKbd(
                            containerShortcutLabel,
                            liveToolsEnabled && !showContainerBadge
                          )}
                      </SidebarMenuButton>
                    );
                  })()}
                  {showContainerBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', {
                        count: containerCacheCount,
                      })}
                      data-testid="site-nav-container-cache-count"
                    >
                      {containerCacheCount}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                {site?.runtime === 'dotnet' && (
                  <SidebarMenuItem>
                    {(() => {
                      const dotnetExecShortcutNum = getWorkspaceTabShortcutNumber(
                        site?.runtime,
                        'dotnet_exec'
                      );
                      const dotnetExecShortcutLabel =
                        dotnetExecShortcutNum !== null
                          ? `${modKeyLabel}${dotnetExecShortcutNum}`
                          : null;
                      return (
                        <SidebarMenuButton
                          isActive={!gateActive && tab === 'dotnet_exec'}
                          aria-current={!gateActive && tab === 'dotnet_exec' ? 'page' : undefined}
                          aria-keyshortcuts={
                            dotnetExecShortcutNum !== null
                              ? `${ariaModKey}+${dotnetExecShortcutNum}`
                              : undefined
                          }
                          disabled={!liveToolsEnabled}
                          tooltip={
                            cachedMode
                              ? t('ws.cached_tool_tooltip')
                              : liveToolsEnabled
                                ? dotnetExecShortcutLabel
                                  ? {
                                      children: renderShortcutTooltip(
                                        t('nav.dotnet_exec'),
                                        dotnetExecShortcutLabel
                                      ),
                                    }
                                  : t('nav.dotnet_exec')
                                : t('de.offline')
                          }
                          data-testid="site-nav-dotnet-exec"
                          onClick={() => onSwitchTab('dotnet_exec')}
                        >
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} />
                          <span>{t('nav.dotnet_exec')}</span>
                          {dotnetExecShortcutLabel &&
                            renderSidebarKbd(
                              dotnetExecShortcutLabel,
                              liveToolsEnabled && !showDotNetExecBadge
                            )}
                        </SidebarMenuButton>
                      );
                    })()}
                    {showDotNetExecBadge && (
                      <SidebarMenuBadge
                        aria-label={t('ws.badge_cached_count', {
                          count: cacheSummary?.dotnet_exec ?? 0,
                        })}
                        data-testid="site-nav-dotnet-exec-cache-count"
                      >
                        {cacheSummary?.dotnet_exec}
                      </SidebarMenuBadge>
                    )}
                  </SidebarMenuItem>
                )}
                {site?.runtime === 'java' && (
                  <SidebarMenuItem>
                    {(() => {
                      const javaExecShortcutNum = getWorkspaceTabShortcutNumber(
                        site?.runtime,
                        'java_exec'
                      );
                      const javaExecShortcutLabel =
                        javaExecShortcutNum !== null
                          ? `${modKeyLabel}${javaExecShortcutNum}`
                          : null;
                      return (
                        <SidebarMenuButton
                          isActive={!gateActive && tab === 'java_exec'}
                          aria-current={!gateActive && tab === 'java_exec' ? 'page' : undefined}
                          aria-keyshortcuts={
                            javaExecShortcutNum !== null
                              ? `${ariaModKey}+${javaExecShortcutNum}`
                              : undefined
                          }
                          disabled={!liveToolsEnabled}
                          tooltip={
                            cachedMode
                              ? t('ws.cached_tool_tooltip')
                              : liveToolsEnabled
                                ? javaExecShortcutLabel
                                  ? {
                                      children: renderShortcutTooltip(
                                        t('nav.java_exec'),
                                        javaExecShortcutLabel
                                      ),
                                    }
                                  : t('nav.java_exec')
                                : t('je.offline')
                          }
                          data-testid="site-nav-java-exec"
                          onClick={() => onSwitchTab('java_exec')}
                        >
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} />
                          <span>{t('nav.java_exec')}</span>
                          {javaExecShortcutLabel &&
                            renderSidebarKbd(
                              javaExecShortcutLabel,
                              liveToolsEnabled && !showJavaExecBadge
                            )}
                        </SidebarMenuButton>
                      );
                    })()}
                    {showJavaExecBadge && (
                      <SidebarMenuBadge
                        aria-label={t('ws.badge_cached_count', {
                          count: cacheSummary?.java_exec ?? 0,
                        })}
                        data-testid="site-nav-java-exec-cache-count"
                      >
                        {cacheSummary?.java_exec}
                      </SidebarMenuBadge>
                    )}
                  </SidebarMenuItem>
                )}
                {site?.runtime === 'java' && (
                  <SidebarMenuItem>
                    {(() => {
                      const javaInspectorShortcutNum = getWorkspaceTabShortcutNumber(
                        site?.runtime,
                        'java_inspector'
                      );
                      const javaInspectorShortcutLabel =
                        javaInspectorShortcutNum !== null
                          ? `${modKeyLabel}${javaInspectorShortcutNum}`
                          : null;
                      return (
                        <SidebarMenuButton
                          isActive={!gateActive && tab === 'java_inspector'}
                          aria-current={
                            !gateActive && tab === 'java_inspector' ? 'page' : undefined
                          }
                          aria-keyshortcuts={
                            javaInspectorShortcutNum !== null
                              ? `${ariaModKey}+${javaInspectorShortcutNum}`
                              : undefined
                          }
                          disabled={!liveToolsEnabled}
                          tooltip={
                            cachedMode
                              ? t('ws.cached_tool_tooltip')
                              : liveToolsEnabled
                                ? javaInspectorShortcutLabel
                                  ? {
                                      children: renderShortcutTooltip(
                                        t('nav.java_inspector'),
                                        javaInspectorShortcutLabel
                                      ),
                                    }
                                  : t('nav.java_inspector')
                                : t('ji.offline')
                          }
                          data-testid="site-nav-java-inspector"
                          onClick={() => onSwitchTab('java_inspector')}
                        >
                          <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
                          <span>{t('nav.java_inspector')}</span>
                          {javaInspectorShortcutLabel &&
                            renderSidebarKbd(
                              javaInspectorShortcutLabel,
                              liveToolsEnabled && !showJavaInspectorBadge
                            )}
                        </SidebarMenuButton>
                      );
                    })()}
                    {showJavaInspectorBadge && (
                      <SidebarMenuBadge
                        aria-label={t('ws.badge_cached_count', {
                          count: cacheSummary?.java_inspector ?? 0,
                        })}
                        data-testid="site-nav-java-inspector-cache-count"
                      >
                        {cacheSummary?.java_inspector}
                      </SidebarMenuBadge>
                    )}
                  </SidebarMenuItem>
                )}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        )}

        <SidebarGroup
          data-scroll-group={t('nav.site_extensions')}
          data-testid="site-nav-group-extensions"
        >
          <SidebarGroupLabel>{t('nav.site_extensions')}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                {(() => {
                  const pluginsShortcutNum = getWorkspaceTabShortcutNumber(
                    site?.runtime,
                    'plugins'
                  );
                  const pluginsShortcutLabel =
                    pluginsShortcutNum !== null ? `${modKeyLabel}${pluginsShortcutNum}` : null;
                  return (
                    <SidebarMenuButton
                      isActive={!gateActive && tab === 'plugins'}
                      aria-current={!gateActive && tab === 'plugins' ? 'page' : undefined}
                      aria-keyshortcuts={
                        pluginsShortcutNum !== null
                          ? `${ariaModKey}+${pluginsShortcutNum}`
                          : undefined
                      }
                      disabled={!liveToolsEnabled}
                      tooltip={
                        cachedMode
                          ? t('ws.cached_tool_tooltip')
                          : liveToolsEnabled
                            ? pluginsShortcutLabel
                              ? {
                                  children: renderShortcutTooltip(
                                    t('nav.plugins'),
                                    pluginsShortcutLabel
                                  ),
                                }
                              : t('nav.plugins')
                            : t('plugins.offline')
                      }
                      data-testid="site-nav-plugins"
                      onClick={() => onSwitchTab('plugins')}
                    >
                      <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} />
                      <span>{t('nav.plugins')}</span>
                      {pluginsShortcutLabel &&
                        renderSidebarKbd(
                          pluginsShortcutLabel,
                          liveToolsEnabled && !showPluginsBadge
                        )}
                    </SidebarMenuButton>
                  );
                })()}
                {showPluginsBadge && (
                  <SidebarMenuBadge
                    aria-label={t('ws.badge_cached_count', { count: pluginsBadgeCount })}
                    data-testid="site-nav-plugins-cache-count"
                  >
                    {pluginsBadgeCount}
                  </SidebarMenuBadge>
                )}
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter className="border-t border-sidebar-border/70">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              navSelectable={false}
              tooltip={t('nav.control_hub')}
              data-testid="focus-main-window-btn"
              onClick={() => focusControlHubWindow(desktopMode)}
            >
              <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} />
              <span>{t('nav.control_hub')}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
    </Sidebar>
  );
};
