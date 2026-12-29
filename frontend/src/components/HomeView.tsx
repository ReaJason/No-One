import React, { useEffect, useState } from 'react';
import { cn } from 'cn';

import { DeferredImportSiteModal as ImportSiteModal } from '@/components/DeferredImportSiteModal';
import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { SitesView } from '@/components/SitesView';
import { SitesOnboardingView } from '@/components/sites/SitesOnboardingView';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { finalizeSiteShareImport } from '@/lib/site/siteShare';
import {
  DEFAULT_GROUP_ID,
  type ConnectionPatch,
  type RuntimeType,
  type Site,
  type SiteGroup,
  type SiteTab,
} from '@/types';

interface Props {
  sites: Site[];
  groups: SiteGroup[];
  openSiteIds: Set<string>;
  autoOpenCreateSite?: boolean;
  initialCreateRuntime?: RuntimeType;
  initialCreateProfileId?: string;
  initialCreateConnectionPatch?: ConnectionPatch;
  onConsumeAutoOpenCreateSite?: () => void;
  initialSearchQuery?: string;
  searchQuerySyncNonce?: number;
  onEnterSite: (site: Site, tab?: SiteTab) => Promise<void> | void;
  onRefresh: (broadcastSiteId?: string) => Promise<void>;
  onSelectGroup: (groupId: string | null) => void;
  onCreateGroup: (parentId?: string | null) => void;
  onOpenTrafficProfilesLibrary: () => void;
  onOpenGenerator?: (profileId?: string) => void;
  onOpenProxyPresetsSettings?: () => void;
  onOpenOpsecSettings?: () => void;
  onOpenTunnelProxies?: () => void;
  onOpenMcpAccess: () => void;
}

export const HomeView: React.FC<Props> = ({
  sites,
  groups,
  openSiteIds,
  autoOpenCreateSite = false,
  initialCreateRuntime,
  initialCreateProfileId,
  initialCreateConnectionPatch,
  onConsumeAutoOpenCreateSite,
  initialSearchQuery,
  searchQuerySyncNonce = 0,
  onEnterSite,
  onRefresh,
  onSelectGroup,
  onCreateGroup,
  onOpenTrafficProfilesLibrary,
  onOpenGenerator,
  onOpenProxyPresetsSettings,
  onOpenOpsecSettings,
  onOpenTunnelProxies,
  onOpenMcpAccess,
}) => {
  const { t } = useI18n();

  const [configModalOpen, setConfigModalOpen] = useState(false);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [createDefaultRuntime, setCreateDefaultRuntime] = useState<RuntimeType | undefined>(
    undefined
  );
  const [createDefaultProfileId, setCreateDefaultProfileId] = useState<string | undefined>(
    undefined
  );
  const [createDefaultConnectionPatch, setCreateDefaultConnectionPatch] = useState<
    ConnectionPatch | undefined
  >(undefined);

  useEffect(() => {
    if (!autoOpenCreateSite) return;
    setCreateDefaultRuntime(initialCreateRuntime);
    setCreateDefaultProfileId(initialCreateProfileId);
    setCreateDefaultConnectionPatch(initialCreateConnectionPatch);
    setConfigModalOpen(true);
    onConsumeAutoOpenCreateSite?.();
  }, [
    autoOpenCreateSite,
    initialCreateRuntime,
    initialCreateProfileId,
    initialCreateConnectionPatch,
    onConsumeAutoOpenCreateSite,
  ]);

  function openCreateModal(initialRuntime?: RuntimeType) {
    setCreateDefaultRuntime(initialRuntime);
    setCreateDefaultProfileId(undefined);
    setCreateDefaultConnectionPatch(undefined);
    setConfigModalOpen(true);
  }

  return (
    <div
      className={cn('flex flex-col gap-6', sites.length > 0 && 'min-h-0 flex-1 overflow-hidden')}
      data-testid="home-view"
    >
      {sites.length === 0 ? (
        <SitesOnboardingView
          onStartWizard={openCreateModal}
          onImportSite={() => setImportModalOpen(true)}
          onOpenGenerator={onOpenGenerator ? () => onOpenGenerator() : undefined}
          onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
          onOpenMcpAccess={onOpenMcpAccess}
        />
      ) : (
        <section
          className="flex min-h-0 flex-1 flex-col overflow-hidden"
          data-testid="home-fleet-section"
        >
          <SitesView
            sites={sites}
            groups={groups}
            selectedGroupId={null}
            initialSearchQuery={initialSearchQuery}
            searchQuerySyncNonce={searchQuerySyncNonce}
            openSiteIds={openSiteIds}
            onSelectGroup={onSelectGroup}
            onCreateGroup={onCreateGroup}
            onEnterSite={onEnterSite}
            onRefresh={onRefresh}
            onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
            onOpenGenerator={onOpenGenerator}
            onOpenProxyPresetsSettings={onOpenProxyPresetsSettings}
            onOpenOpsecSettings={onOpenOpsecSettings}
            onOpenTunnelProxies={onOpenTunnelProxies}
          />
        </section>
      )}

      <SiteConfigModal
        open={configModalOpen}
        onOpenChange={(nextOpen) => {
          setConfigModalOpen(nextOpen);
          if (!nextOpen) {
            setCreateDefaultRuntime(undefined);
            setCreateDefaultProfileId(undefined);
            setCreateDefaultConnectionPatch(undefined);
          }
        }}
        site={null}
        groups={groups}
        allSites={sites}
        defaultGroupId={DEFAULT_GROUP_ID}
        defaultRuntime={createDefaultRuntime}
        defaultTrafficProfileId={createDefaultProfileId}
        defaultConnectionPatch={createDefaultConnectionPatch}
        onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
        onOpenGenerator={onOpenGenerator}
        onOpenProxyPresetsSettings={onOpenProxyPresetsSettings}
        onOpenOpsecSettings={onOpenOpsecSettings}
        onSwitchToImport={() => setImportModalOpen(true)}
        onCreated={async (created, { enterAfter }) => {
          await onRefresh(created.id);
          if (enterAfter) {
            await onEnterSite(created);
          } else {
            pushToast(t('sites.toast_added', { name: created.name }), 'success', 5500, {
              label: t('sites.enter_site'),
              testId: 'enter-created-site-btn',
              onClick: () => void onEnterSite(created),
            });
          }
        }}
      />

      <ImportSiteModal
        open={importModalOpen}
        onOpenChange={setImportModalOpen}
        groups={groups}
        defaultGroupId={DEFAULT_GROUP_ID}
        onManageProxyPresets={onOpenProxyPresetsSettings}
        onImported={(res, { enterSite }) =>
          finalizeSiteShareImport(res, {
            enterSite,
            t,
            onRefresh,
            onEnterSite,
          })
        }
      />
    </div>
  );
};
