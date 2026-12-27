import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AppWindowIcon,
  Download01Icon,
  Globe02Icon,
  McpServerIcon,
  PlusSignIcon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { DeferredImportSiteModal as ImportSiteModal } from '@/components/DeferredImportSiteModal';
import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { SitesView } from '@/components/SitesView';
import { SitesOnboardingView } from '@/components/sites/SitesOnboardingView';
import type { SitesStatusFilter } from '@/components/sites/SitesSummaryBar';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { dismissToast, pushProgressToast, pushToast, resolveToast } from '@/components/ui/toast';
import { pushNotification } from '@/components/ui/notifications';
import { TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { computeHomeSiteMetrics } from '@/lib/homeMetrics';
import { finalizeSiteShareImport } from '@/lib/siteShare';
import {
  DEFAULT_GROUP_ID,
  type ConnectionPatch,
  type MCPStatus,
  type RuntimeType,
  type Site,
  type SiteGroup,
  type SiteTab,
} from '@/types';

interface Props {
  sites: Site[];
  groups: SiteGroup[];
  openSiteIds: Set<string>;
  mcpStatus?: MCPStatus;
  mcpHost: string;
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
  mcpStatus,
  mcpHost,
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
  const fleetSectionRef = useRef<HTMLElement | null>(null);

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
  const [fleetFilter, setFleetFilter] = useState<SitesStatusFilter>('all');
  const [filterSyncNonce, setFilterSyncNonce] = useState(0);
  const [checkingAll, setCheckingAll] = useState(false);

  const showCheckingAllSpinner = useDelayedLoading(checkingAll);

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

  useEffect(() => {
    if (searchQuerySyncNonce > 0) {
      fleetSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  }, [searchQuerySyncNonce]);

  const metrics = useMemo(() => computeHomeSiteMetrics(sites), [sites]);

  const openSitesList = useMemo(
    () => sites.filter((s) => openSiteIds.has(s.id)),
    [sites, openSiteIds]
  );

  const checkableCount = useMemo(
    () => sites.filter((s) => !s.archived_at && Boolean(s.endpoint) && s.credential_bound).length,
    [sites]
  );

  function openCreateModal(initialRuntime?: RuntimeType) {
    setCreateDefaultRuntime(initialRuntime);
    setCreateDefaultProfileId(undefined);
    setCreateDefaultConnectionPatch(undefined);
    setConfigModalOpen(true);
  }

  function jumpToFleet(filter: SitesStatusFilter) {
    setFleetFilter(filter);
    setFilterSyncNonce((n) => n + 1);
    fleetSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }

  async function handleCheckAll() {
    const targets = sites.filter(
      (s) => !s.archived_at && Boolean(s.endpoint) && s.credential_bound
    );
    if (targets.length === 0) {
      pushToast(t('sites.toast_no_checkable'), 'info');
      return;
    }
    setCheckingAll(true);
    const progressToastId = pushProgressToast(
      t('sites.toast_checking_progress', { count: targets.length })
    );

    try {
      let reachable = 0;
      await Promise.allSettled(
        targets.map(async (site) => {
          await api.checkConnection(site.id);
          reachable++;
        })
      );

      await onRefresh('');
      const summaryText = t('sites.toast_check_complete', { ok: reachable, total: targets.length });
      const hasFailures = reachable < targets.length;
      if (typeof document !== 'undefined' && document.hidden) {
        dismissToast(progressToastId);
        pushNotification({
          title: t('sites.notif_check_complete_title'),
          body: summaryText,
          tone: hasFailures ? 'warning' : 'success',
          requiresDecision: hasFailures,
          actions: hasFailures
            ? [
                {
                  label: t('sites.toast_view_attention'),
                  primary: true,
                  onClick: () => jumpToFleet('attention'),
                },
              ]
            : undefined,
        });
      } else {
        resolveToast(progressToastId, {
          message: summaryText,
          tone: hasFailures ? 'info' : 'success',
          action: hasFailures
            ? {
                label: t('sites.toast_view_attention'),
                onClick: () => jumpToFleet('attention'),
              }
            : undefined,
        });
      }
    } catch (err) {
      dismissToast(progressToastId);
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setCheckingAll(false);
    }
  }

  const { connectedPct, offlinePct } = metrics;

  return (
    <div className="flex flex-col gap-6" data-testid="home-view">
      {sites.length === 0 ? (
        <SitesOnboardingView
          onStartWizard={openCreateModal}
          onImportSite={() => setImportModalOpen(true)}
          onOpenGenerator={onOpenGenerator ? () => onOpenGenerator() : undefined}
          onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
          onOpenMcpAccess={onOpenMcpAccess}
        />
      ) : (
        <>
          {/* Primary Actions Bar */}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {checkableCount > 0 && (
              <Button
                variant="outline"
                size="sm"
                data-testid="check-all-sites-btn"
                disabled={checkingAll}
                onClick={() => void handleCheckAll()}
              >
                {showCheckingAllSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {showCheckingAllSpinner ? t('sites.checking') : t('sites.check_all')}
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              data-testid="open-import-site-btn"
              onClick={() => setImportModalOpen(true)}
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('import_site.open_btn')}
            </Button>
            <Button size="sm" data-testid="open-create-site-btn" onClick={() => openCreateModal()}>
              <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
              {t('sites.new_site')}
            </Button>
          </div>

          {/* KPI Overview Cards */}
          <div
            className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
            data-testid="home-kpi-grid"
          >
            <button
              type="button"
              data-testid="home-kpi-sites"
              onClick={() => jumpToFleet('all')}
              className="flex cursor-pointer flex-col gap-2 sm:grid sm:grid-rows-subgrid sm:row-span-3 sm:gap-3 rounded-2xl border border-border bg-card p-4 text-start transition-colors hover:border-foreground/25 hover:bg-muted/25"
            >
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{t('home.kpi_sites_label')}</span>
                <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} className="size-4" />
              </div>
              <div className="flex items-baseline gap-2">
                <span className="font-mono text-2xl font-semibold tabular-nums text-foreground">
                  {metrics.activeTotal}
                </span>
                <span className="font-mono text-xs tabular-nums text-status-ok">
                  {connectedPct}%
                </span>
              </div>
              <div className="flex flex-col gap-2">
                <div className="flex h-2 w-full overflow-hidden rounded-full bg-muted">
                  {connectedPct > 0 && (
                    <span className="bg-status-ok" style={{ width: `${connectedPct}%` }} />
                  )}
                  {offlinePct > 0 && (
                    <span className="bg-destructive" style={{ width: `${offlinePct}%` }} />
                  )}
                </div>
                <span className="text-2xs text-muted-foreground">
                  {metrics.archived > 0
                    ? t('home.kpi_sites_sub_archived', {
                        connected: metrics.connected,
                        offline: metrics.offline,
                        pending: metrics.pending,
                        archived: metrics.archived,
                      })
                    : t('home.kpi_sites_sub', {
                        connected: metrics.connected,
                        offline: metrics.offline,
                        pending: metrics.pending,
                      })}
                </span>
              </div>
            </button>

            <button
              type="button"
              data-testid="home-kpi-attention"
              onClick={() => jumpToFleet(metrics.attentionSites.length > 0 ? 'attention' : 'all')}
              className={cn(
                'flex cursor-pointer flex-col gap-2 sm:grid sm:grid-rows-subgrid sm:row-span-3 sm:gap-3 rounded-2xl border p-4 text-start transition-colors',
                metrics.attentionSites.length > 0
                  ? 'border-status-warn/40 bg-status-warn/5 hover:bg-status-warn/10'
                  : 'border-border bg-card hover:border-foreground/25 hover:bg-muted/25'
              )}
            >
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{t('home.kpi_attention_label')}</span>
                <HugeiconsIcon
                  icon={Alert02Icon}
                  strokeWidth={2}
                  className={cn(
                    'size-4',
                    metrics.attentionSites.length > 0 ? 'text-status-warn' : 'text-muted-foreground'
                  )}
                />
              </div>
              <span
                className={cn(
                  'font-mono text-2xl font-semibold tabular-nums',
                  metrics.attentionSites.length > 0 ? 'text-status-warn' : 'text-foreground'
                )}
              >
                {metrics.attentionSites.length}
              </span>
              <span className="text-2xs text-muted-foreground">
                {metrics.attentionSites.length > 0
                  ? t('home.kpi_attention_detail', {
                      offline: metrics.offline,
                      drift: metrics.drift,
                      rebind: metrics.rebind,
                    })
                  : metrics.connected === 0 && metrics.pending > 0
                    ? t('home.kpi_attention_pending', { pending: metrics.pending })
                    : t('home.kpi_attention_ok')}
              </span>
            </button>

            <div
              className="flex flex-col gap-2 rounded-3xl border border-border bg-card p-4 sm:grid sm:grid-rows-subgrid sm:row-span-3 sm:gap-3"
              data-testid="home-kpi-windows"
            >
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{t('home.kpi_windows_label')}</span>
                <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} className="size-4" />
              </div>
              <span className="font-mono text-2xl font-semibold tabular-nums text-foreground">
                {openSitesList.length}
              </span>
              {openSitesList.length > 0 ? (
                <div className="flex flex-wrap items-center gap-1">
                  {openSitesList.slice(0, 3).map((st) => (
                    <button
                      key={st.id}
                      type="button"
                      onClick={() => void onEnterSite(st)}
                      className="inline-flex max-w-28 cursor-pointer items-center gap-1 rounded-sm border border-border bg-muted/40 px-2 py-1 text-3xs font-medium text-foreground hover:border-primary/40 hover:text-primary"
                    >
                      <span className="size-2 shrink-0 rounded-full bg-primary" />
                      <TruncatedTooltip focusable={false} content={st.name}>
                        {st.name}
                      </TruncatedTooltip>
                    </button>
                  ))}
                  {openSitesList.length > 3 && (
                    <span
                      data-testid="home-kpi-windows-overflow"
                      className="inline-flex items-center rounded-sm border border-border bg-muted/60 px-2 py-1 font-mono text-3xs font-medium tabular-nums text-muted-foreground"
                    >
                      +{openSitesList.length - 3}
                    </span>
                  )}
                </div>
              ) : (
                <span className="text-2xs text-muted-foreground">{t('home.kpi_windows_none')}</span>
              )}
            </div>

            <button
              type="button"
              data-testid="home-kpi-mcp"
              onClick={onOpenMcpAccess}
              className="flex cursor-pointer flex-col gap-2 sm:grid sm:grid-rows-subgrid sm:row-span-3 sm:gap-3 rounded-2xl border border-border bg-card p-4 text-start transition-colors hover:border-foreground/25 hover:bg-muted/25"
            >
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{t('home.kpi_mcp_label')}</span>
                <HugeiconsIcon icon={McpServerIcon} strokeWidth={2} className="size-4" />
              </div>
              <div className="flex items-center gap-2">
                <span
                  aria-hidden="true"
                  className={cn(
                    'size-2 shrink-0 rounded-full',
                    mcpStatus?.running ? 'bg-status-ok' : 'bg-muted-foreground/40'
                  )}
                />
                <span className="font-heading text-sm font-semibold text-foreground">
                  {mcpStatus?.running ? t('nav.mcp_running') : t('nav.mcp_stopped')}
                </span>
              </div>
              <TruncatedTooltip
                content={
                  mcpStatus?.running && mcpHost
                    ? t('home.kpi_mcp_running', { host: mcpHost })
                    : t('home.kpi_mcp_stopped')
                }
                focusable={false}
                className="font-mono text-2xs tabular-nums text-muted-foreground"
              >
                {mcpStatus?.running && mcpHost
                  ? t('home.kpi_mcp_running', { host: mcpHost })
                  : t('home.kpi_mcp_stopped')}
              </TruncatedTooltip>
            </button>
          </div>

          {/* Global Fleet Directory */}
          <section
            ref={fleetSectionRef}
            className="flex flex-col gap-3 border-t border-border/70 pt-4"
            data-testid="home-fleet-section"
          >
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('nav.sites')}</ZhHeadingText>
            </h2>
            <SitesView
              sites={sites}
              groups={groups}
              selectedGroupId={null}
              initialStatusFilter={fleetFilter}
              filterSyncNonce={filterSyncNonce}
              initialSearchQuery={initialSearchQuery}
              searchQuerySyncNonce={searchQuerySyncNonce}
              embeddedInHome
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
        </>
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
