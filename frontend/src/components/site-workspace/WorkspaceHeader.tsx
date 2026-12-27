import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Search01Icon, Settings01Icon } from '@hugeicons/core-free-icons';

import { ConnectionInspectorPopover } from '@/components/sites/ConnectionInspectorPopover';
import {
  renderShortcutTooltip,
  type GateState,
} from '@/components/site-workspace/workspaceHelpers';
import { UpdateHeaderButton } from '@/components/UpdateHeaderButton';
import { Button } from '@/components/ui/button';
import { MiddleTruncate } from '@/components/ui/middle-truncate';
import { NotificationBell } from '@/components/ui/notifications';
import { Separator } from '@/components/ui/separator';
import { SidebarTrigger } from '@/components/ui/sidebar';
import { TooltipGroup, TooltipGroupStrip, TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { Site } from '@/types';

interface WorkspaceHeaderProps {
  headerTitle: string;
  site: Site | null;
  appVersion: string | undefined;
  isMac: boolean;
  modKeyLabel: string;
  ariaModKey: string;
  inspectorOpen: boolean;
  onInspectorOpenChange: (open: boolean) => void;
  gateState: GateState;
  cachedMode: boolean;
  gateActive: boolean;
  liveRttMs: number | null;
  refreshing: boolean;
  reconnecting: boolean;
  transportChanging: boolean;
  siteHasDrift: boolean;
  inspectorError: string;
  onDismissInspectorError: () => void;
  onOpenQuickSwitcher: () => void;
  onBeforeUpdateRestart: () => Promise<void>;
  onRefreshStatus: () => void;
  onReconnect: () => void;
  onEnterCachedMode: () => void;
  onOpenSettings: () => void;
  onUpgradeTransport: () => void;
  onDowngradeTransport: () => void;
}

export const WorkspaceHeader: React.FC<WorkspaceHeaderProps> = ({
  headerTitle,
  site,
  appVersion,
  isMac,
  modKeyLabel,
  ariaModKey,
  inspectorOpen,
  onInspectorOpenChange,
  gateState,
  cachedMode,
  gateActive,
  liveRttMs,
  refreshing,
  reconnecting,
  transportChanging,
  siteHasDrift,
  inspectorError,
  onDismissInspectorError,
  onOpenQuickSwitcher,
  onBeforeUpdateRestart,
  onRefreshStatus,
  onReconnect,
  onEnterCachedMode,
  onOpenSettings,
  onUpgradeTransport,
  onDowngradeTransport,
}) => {
  const { t } = useI18n();

  return (
    <header className="window-drag titlebar-inset-when-collapsed sticky top-0 z-10 flex h-12 shrink-0 items-center justify-between gap-3 border-b bg-background/95 px-4 backdrop-blur-xs transition-[padding] duration-250 ease-(--nav-ease)">
      <div className="flex min-w-0 items-center gap-3">
        <SidebarTrigger />
        <div className="flex min-w-0 items-baseline gap-2">
          <h1 className="shrink-0 font-heading text-sm font-semibold">{headerTitle}</h1>
          {site?.endpoint ? (
            <>
              <span aria-hidden="true" className="shrink-0 text-muted-foreground">
                ·
              </span>
              <MiddleTruncate
                text={site.endpoint}
                className="min-w-0 font-mono text-xs text-muted-foreground select-text"
                tooltipSide="bottom"
                data-testid="site-header-endpoint"
              />
            </>
          ) : null}
        </div>
      </div>

      <TooltipGroup side="bottom" sideOffset={4} className="flex shrink-0 items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          className="gap-2 text-muted-foreground hover:text-foreground"
          data-testid="quick-switcher-trigger"
          onClick={onOpenQuickSwitcher}
        >
          <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-4" />
          <span className="hidden sm:inline">{t('nav.search')}</span>
          <span className="hidden font-mono text-3xs text-muted-foreground sm:inline">
            {isMac ? '⌘K' : 'Ctrl+K'}
          </span>
        </Button>
        <UpdateHeaderButton currentVersion={appVersion} beforeRestart={onBeforeUpdateRestart} />
        {site && (
          <ConnectionInspectorPopover
            site={site}
            open={inspectorOpen}
            onOpenChange={onInspectorOpenChange}
            gateState={gateState}
            cachedMode={cachedMode}
            gateActive={gateActive}
            liveRttMs={liveRttMs}
            refreshing={refreshing}
            reconnecting={reconnecting}
            transportChanging={transportChanging}
            siteHasDrift={siteHasDrift}
            inspectorError={inspectorError}
            shortcutLabel={`${modKeyLabel}I`}
            ariaKeyShortcut={`${ariaModKey}+I`}
            onDismissInspectorError={onDismissInspectorError}
            onRefreshStatus={onRefreshStatus}
            onReconnect={onReconnect}
            onEnterCachedMode={onEnterCachedMode}
            onOpenSettings={onOpenSettings}
            onUpgradeTransport={onUpgradeTransport}
            onDowngradeTransport={onDowngradeTransport}
            t={t}
          />
        )}
        {site && <Separator orientation="vertical" className="h-4" />}
        <TooltipGroupStrip className="flex items-center gap-1">
          {site && (
            <TooltipLabel
              content={renderShortcutTooltip(t('ws.settings_tooltip'), `${modKeyLabel},`)}
              side="bottom"
            >
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('ws.settings_tooltip')}
                aria-keyshortcuts={`${ariaModKey}+,`}
                data-testid="site-settings-btn"
                onClick={onOpenSettings}
              >
                <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
          )}
          <NotificationBell />
        </TooltipGroupStrip>
      </TooltipGroup>
    </header>
  );
};
