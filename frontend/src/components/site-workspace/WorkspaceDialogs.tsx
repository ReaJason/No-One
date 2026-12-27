import React from 'react';

import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { OpsecAlertHost } from '@/components/OpsecAlertHost';
import { QuickSwitcher } from '@/components/QuickSwitcher';
import type { GateState } from '@/components/site-workspace/workspaceHelpers';
import type { PendingTabSwitch } from '@/components/site-workspace/workspaceUiReducer';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { NotificationHost } from '@/components/ui/notifications';
import { Toaster } from '@/components/ui/toast';
import type { HubTab } from '@/lib/hubRoute';
import { useI18n } from '@/lib/i18n';
import { focusControlHubWindow } from '@/lib/windowSync';
import type { Site, SiteGroup, SiteTab } from '@/types';

interface WorkspaceDialogsProps {
  site: Site | null;
  groups: SiteGroup[];
  allSites: Site[];
  openSiteIds: Set<string>;
  desktopMode: boolean | undefined;
  tab: SiteTab;
  gateState: GateState;
  cachedMode: boolean;
  gateActive: boolean;
  settingsOpen: boolean;
  onSettingsOpenChange: (open: boolean) => void;
  onSiteConfigUpdated: (updated: Site, options?: { skipAutoProbe?: boolean }) => Promise<void>;
  pendingTabSwitch: PendingTabSwitch | null;
  dirtyFilePath: string;
  onCancelPendingTabSwitch: () => void;
  onConfirmDiscardTabSwitch: () => void;
  quickOpen: boolean;
  onQuickOpenChange: (open: boolean) => void;
  onQuickSelectCurrentSiteTab: (targetTab: SiteTab) => void;
  onQuickEnterSite: (targetSite: Site, targetTab?: SiteTab) => Promise<void>;
  onQuickSelectGroup: (groupId: string) => void;
  onQuickSwitchHubTab: (hubTab: HubTab) => void;
  onQuickNewSite: () => void;
  onQuickGenerateArtifact: () => void;
  onQuickOpenSiteSettings?: () => void;
  onQuickOpenConnectionInspector?: () => void;
  onQuickRefreshSiteStatus?: () => void;
}

export const WorkspaceDialogs: React.FC<WorkspaceDialogsProps> = ({
  site,
  groups,
  allSites,
  openSiteIds,
  desktopMode,
  tab,
  cachedMode,
  gateActive,
  settingsOpen,
  onSettingsOpenChange,
  onSiteConfigUpdated,
  pendingTabSwitch,
  dirtyFilePath,
  onCancelPendingTabSwitch,
  onConfirmDiscardTabSwitch,
  quickOpen,
  onQuickOpenChange,
  onQuickSelectCurrentSiteTab,
  onQuickEnterSite,
  onQuickSelectGroup,
  onQuickSwitchHubTab,
  onQuickNewSite,
  onQuickGenerateArtifact,
  onQuickOpenSiteSettings,
  onQuickOpenConnectionInspector,
  onQuickRefreshSiteStatus,
}) => {
  const { t } = useI18n();

  return (
    <>
      {site && (
        <SiteConfigModal
          open={settingsOpen}
          onOpenChange={onSettingsOpenChange}
          site={site}
          groups={groups}
          allSites={allSites}
          onOpenProxyPresetsSettings={() =>
            void focusControlHubWindow(desktopMode, {
              tab: 'settings',
              settingsTab: 'proxy_presets',
            })
          }
          onUpdated={onSiteConfigUpdated}
        />
      )}
      <AlertDialog
        open={pendingTabSwitch !== null}
        onOpenChange={(open) => {
          if (!open) onCancelPendingTabSwitch();
        }}
      >
        <AlertDialogContent data-testid="ws-unsaved-tab-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('fm.discard_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('fm.discard_desc', { path: dirtyFilePath })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="ws-unsaved-keep-btn" onClick={onCancelPendingTabSwitch}>
              {t('fm.keep_editing')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="ws-unsaved-discard-btn"
              onClick={onConfirmDiscardTabSwitch}
            >
              {t('fm.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <QuickSwitcher
        open={quickOpen}
        onOpenChange={onQuickOpenChange}
        sites={allSites}
        groups={groups}
        openSiteIds={openSiteIds}
        currentSite={site}
        currentSiteTab={tab}
        currentSiteCachedMode={cachedMode}
        currentSiteGateActive={gateActive}
        onSelectCurrentSiteTab={onQuickSelectCurrentSiteTab}
        onEnterSite={onQuickEnterSite}
        onSelectGroup={onQuickSelectGroup}
        onSwitchHubTab={onQuickSwitchHubTab}
        onNewSite={onQuickNewSite}
        onGenerateArtifact={onQuickGenerateArtifact}
        onOpenSiteSettings={onQuickOpenSiteSettings}
        onOpenConnectionInspector={onQuickOpenConnectionInspector}
        onRefreshSiteStatus={onQuickRefreshSiteStatus}
      />
      <Toaster />
      <NotificationHost />
      <OpsecAlertHost />
    </>
  );
};
