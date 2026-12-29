import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  ArchiveIcon,
  ArrowUpRight01Icon,
  CommandLineIcon,
  Copy01Icon,
  CpuIcon,
  Database01Icon,
  Database02Icon,
  Folder01Icon,
  Link01Icon,
  PencilEdit01Icon,
  PuzzleIcon,
  Radar01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { classifyError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import {
  partitionSiteCustomHeaders,
  renderStatusBadge,
  renderTLSBadge,
} from '@/components/sites/siteBadges';
import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { Spinner } from '@/components/ui/spinner';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { computeSiteProxyChain, resolveSiteProxyMode } from '@/lib/site/siteProxy';
import { canShareSite, getShareSiteDisabledReason } from '@/lib/site/siteShare';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { hasTrafficProfileDrift, shortContractHash } from '@/lib/traffic/trafficProfile';
import type { Site, SiteTab } from '@/types';

interface Props {
  site: Site | null;
  allSites?: Site[];
  groupPath: string;
  isOpenWindow: boolean;
  rttMs?: number;
  isPinging: boolean;
  isBusy: boolean;
  onClose: () => void;
  onEnterSite: (site: Site, tab?: SiteTab, mode?: 'cached') => void;
  onPingSite: (site: Site) => void;
  onShareSite: (site: Site) => void;
  onEditSite: (site: Site) => void;
  onArchiveToggle: (site: Site) => void;
  onCopyEndpoint: (endpoint: string) => void;
}

export const SiteInspectorSheet: React.FC<Props> = ({
  site,
  allSites = [],
  groupPath,
  isOpenWindow,
  rttMs,
  isPinging,
  isBusy,
  onClose,
  onEnterSite,
  onPingSite,
  onShareSite,
  onEditSite,
  onArchiveToggle,
  onCopyEndpoint,
}) => {
  const { t, locale } = useI18n();
  const showPingSpinner = useDelayedLoading(isPinging);

  if (!site) return null;

  const runtimeMeta = getRuntimeMeta(site.runtime, t);
  const canPing = !site.archived_at && Boolean(site.endpoint) && site.credential_bound;
  const readyForLiveTools =
    !site.archived_at &&
    Boolean(site.endpoint) &&
    site.credential_bound &&
    site.status !== 'pending_deploy';
  const drift = hasTrafficProfileDrift(site);
  const errorInfo = site.last_error ? classifyError(site.last_error, locale) : null;

  const quickTools: Array<{
    id: SiteTab;
    label: string;
    icon: typeof Activity01Icon;
    disabled?: boolean;
    disabledReason?: string;
  }> = [
    { id: 'diagnostics', label: t('sites.inspector_tool_diagnostics'), icon: Activity01Icon },
    {
      id: 'files',
      label: t('sites.inspector_tool_files'),
      icon: Folder01Icon,
      disabled: !readyForLiveTools || site.runtime === 'asp',
      disabledReason:
        site.runtime === 'asp'
          ? t('ws.fm_asp_unsupported')
          : site.archived_at
            ? t('ws.fm_archived')
            : !site.credential_bound
              ? t('ws.fm_need_rebind')
              : !readyForLiveTools
                ? t('ws.fm_need_connect')
                : undefined,
    },
    {
      id: 'terminal',
      label: t('sites.inspector_tool_terminal'),
      icon: CommandLineIcon,
      disabled: !readyForLiveTools || site.runtime === 'asp',
      disabledReason:
        site.runtime === 'asp'
          ? t('term.unsupported')
          : site.archived_at
            ? t('term.archived')
            : !readyForLiveTools
              ? t('ws.fm_need_connect')
              : undefined,
    },
    {
      id: 'portscan',
      label: t('sites.inspector_tool_portscan'),
      icon: Radar01Icon,
      disabled: !readyForLiveTools,
      disabledReason: site.archived_at
        ? t('ws.fm_archived')
        : !readyForLiveTools
          ? t('ws.fm_need_connect')
          : undefined,
    },
    {
      id: 'recon',
      label: t('sites.inspector_tool_recon'),
      icon: Radar01Icon,
      disabled: !readyForLiveTools,
      disabledReason: site.archived_at
        ? t('ws.fm_archived')
        : !readyForLiveTools
          ? t('ws.fm_need_connect')
          : undefined,
    },
    {
      id: 'procnet',
      label: t('sites.inspector_tool_procnet'),
      icon: CpuIcon,
      disabled: !readyForLiveTools,
      disabledReason: site.archived_at
        ? t('ws.fm_archived')
        : !readyForLiveTools
          ? t('ws.fm_need_connect')
          : undefined,
    },
    {
      id: 'plugins',
      label: t('sites.inspector_tool_plugins'),
      icon: PuzzleIcon,
      disabled: !readyForLiveTools,
      disabledReason: site.archived_at
        ? t('ws.fm_archived')
        : !readyForLiveTools
          ? t('ws.fm_need_connect')
          : undefined,
    },
    {
      id: 'database',
      label: t('sites.inspector_tool_database'),
      icon: Database02Icon,
      disabled: !readyForLiveTools,
      disabledReason: site.archived_at
        ? t('ws.fm_archived')
        : !readyForLiveTools
          ? t('ws.fm_need_connect')
          : undefined,
    },
  ];

  return (
    <Sheet
      modal={false}
      open={Boolean(site)}
      onOpenChange={(open, eventDetails) => {
        if (!open) {
          if (eventDetails.reason === 'outside-press' || eventDetails.reason === 'focus-out') {
            const ev = eventDetails.event;
            const relatedTarget =
              ev && 'relatedTarget' in ev ? (ev.relatedTarget as HTMLElement | null) : null;
            const target = ev && 'target' in ev ? (ev.target as HTMLElement | null) : null;
            const candidate = eventDetails.reason === 'focus-out' ? relatedTarget : target;
            if (candidate?.closest('[data-testid^="site-row-"]')) {
              return;
            }
          }
          onClose();
        }
      }}
    >
      <SheetContent
        side="right"
        showOverlay={false}
        className="w-full gap-0 p-0 sm:max-w-md"
        data-testid="site-inspector-sheet"
      >
        <SheetHeader className="border-b border-border px-6 py-4 pe-8">
          <SheetTitle className="flex items-center gap-2">
            <span className="truncate">{site.name}</span>
          </SheetTitle>
          <SheetDescription className="flex flex-wrap items-center gap-2">
            <span>{runtimeMeta.label}</span>
            <span>·</span>
            <span>{groupPath}</span>
          </SheetDescription>
        </SheetHeader>

        <ScrollArea
          className="min-h-0 flex-1"
          viewportClassName="flex flex-col gap-6 px-6 py-4 text-xs"
          padContent={false}
        >
          <section className="flex flex-col gap-4">
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  {renderStatusBadge(site, t)}
                  {rttMs !== undefined && site.status === 'connected' && (
                    <span className="font-mono text-2xs tabular-nums text-status-ok">
                      {rttMs}
                      {'\u00A0'}ms
                    </span>
                  )}
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  className="whitespace-nowrap"
                  data-testid="inspector-open-cached-btn"
                  onClick={() => onEnterSite(site, undefined, 'cached')}
                >
                  <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('sites.open_cached_mode')}
                </Button>
              </div>
              <Button
                size="sm"
                variant="default"
                className="w-full whitespace-nowrap"
                data-testid="inspector-enter-site-btn"
                onClick={() => {
                  onClose();
                  onEnterSite(site);
                }}
              >
                {isOpenWindow ? t('sites.focus') : t('sites.inspector_open_workspace')}
                <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} data-icon="inline-end" />
              </Button>
            </div>

            <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
              <span className="text-xs font-medium text-foreground">
                {t('sites.inspector_quick_tools')}
              </span>
              <TooltipGroup side="top" sideOffset={4} className="grid grid-cols-2 gap-x-2 gap-y-1">
                {quickTools.map((tool) => (
                  <DisabledTooltipWrapper
                    key={tool.id}
                    reason={tool.disabled ? tool.disabledReason : undefined}
                    className="w-full"
                  >
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      className="w-full justify-start"
                      disabled={tool.disabled}
                      onClick={() => onEnterSite(site, tool.id)}
                    >
                      <HugeiconsIcon icon={tool.icon} strokeWidth={2} data-icon="inline-start" />
                      {tool.label}
                    </Button>
                  </DisabledTooltipWrapper>
                ))}
              </TooltipGroup>
            </div>
          </section>

          {errorInfo && (
            <section className="flex flex-col gap-2">
              <span className="font-medium text-foreground">{t('sites.inspector_last_error')}</span>
              <ErrorFeedbackPanel error={errorInfo} compact />
            </section>
          )}

          <section className="flex flex-col gap-3">
            <span className="font-medium text-foreground">
              {t('sites.inspector_transport_section')}
            </span>
            <PropertyList className="select-text">
              <PropertyItem
                label={t('sites.inspector_endpoint')}
                wide
                stacked
                labelClassName="whitespace-nowrap shrink-0"
                valueClassName="flex items-center gap-1"
              >
                <TruncatedTooltip
                  className="font-mono text-foreground"
                  content={site.endpoint || '—'}
                >
                  {site.endpoint || '—'}
                </TruncatedTooltip>
                {site.endpoint && (
                  <TooltipLabel content={t('sites.copy_endpoint')}>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('sites.copy_endpoint')}
                      onClick={() => onCopyEndpoint(site.endpoint)}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                )}
              </PropertyItem>

              <PropertyItem
                label={t('sites.inspector_tls')}
                className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
              >
                {renderTLSBadge(site, t, { detail: true })}
              </PropertyItem>

              <PropertyItem
                label={t('sites.inspector_proxy')}
                className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
                valueClassName="font-mono wrap-anywhere"
              >
                {(() => {
                  const mode = resolveSiteProxyMode(site);
                  if (mode === 'site_proxy' && site.proxy_site_id) {
                    const chain = computeSiteProxyChain(site.proxy_site_id, allSites, {
                      currentSiteId: site.id,
                    });
                    const chainText =
                      chain.hops.length > 0
                        ? chain.hops.map((h) => h.name).join(' → ')
                        : site.proxy_site_id;
                    return (
                      <TruncatedTooltip
                        className="block font-mono text-primary"
                        content={chainText}
                        data-testid="inspector-proxy-chain"
                      >
                        {chainText}
                      </TruncatedTooltip>
                    );
                  }
                  return (
                    <TruncatedTooltip
                      className="block font-mono text-foreground"
                      content={site.proxy_display || undefined}
                    >
                      {site.proxy_display || t('common.none')}
                    </TruncatedTooltip>
                  );
                })()}
              </PropertyItem>

              {(() => {
                const { userHeaders, profileGateHeaders } = partitionSiteCustomHeaders(site);
                return (
                  <PropertyItem
                    label={t('sites.inspector_headers')}
                    className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                    labelClassName="whitespace-nowrap shrink-0"
                    valueClassName="font-mono wrap-anywhere"
                  >
                    {userHeaders.length > 0
                      ? userHeaders.join(', ')
                      : profileGateHeaders.length > 0
                        ? t('sites.inspector_profile_gate_only', {
                            headers: profileGateHeaders.join(', '),
                          })
                        : t('common.none')}
                  </PropertyItem>
                );
              })()}

              <PropertyItem
                label={t('sites.inspector_query_params')}
                className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
                valueClassName="font-mono wrap-anywhere"
              >
                {site.custom_query_param_names && site.custom_query_param_names.length > 0
                  ? site.custom_query_param_names.join(', ')
                  : t('common.none')}
              </PropertyItem>

              <PropertyItem
                label={t('sites.inspector_profile')}
                className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
              >
                <span className="flex flex-wrap items-center gap-2">
                  <span>{site.traffic_profile?.name || t('common.none')}</span>
                  {drift && (
                    <span className="font-medium text-status-warn">{t('sites.profile_drift')}</span>
                  )}
                </span>
              </PropertyItem>

              {site.traffic_profile_hash && (
                <PropertyItem
                  label={t('sites.inspector_contract_hash')}
                  className="grid-cols-[minmax(6rem,auto)_minmax(0,1fr)]"
                  labelClassName="whitespace-nowrap shrink-0"
                  valueClassName="font-mono text-2xs text-muted-foreground"
                >
                  {shortContractHash(site.traffic_profile_hash)}
                </PropertyItem>
              )}
            </PropertyList>
          </section>

          <section className="flex flex-col gap-3">
            <span className="font-medium text-foreground">
              {t('sites.inspector_activity_section')}
            </span>
            <PropertyList className="select-text sm:grid-cols-2">
              <PropertyItem
                label={t('sites.inspector_last_connected')}
                className="grid-cols-[auto_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
              >
                <TooltipLabel
                  content={
                    site.last_connected_at ? formatLocalDateTime(site.last_connected_at) : undefined
                  }
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={site.last_connected_at ? 0 : undefined}
                    className="inline-block rounded-sm tabular-nums outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                  >
                    {formatRelativeTime(site.last_connected_at, locale)}
                  </span>
                </TooltipLabel>
              </PropertyItem>

              <PropertyItem
                label={t('sites.inspector_snapshots')}
                className="grid-cols-[auto_minmax(0,1fr)]"
                labelClassName="whitespace-nowrap shrink-0"
                valueClassName="font-mono tabular-nums"
              >
                {site.snapshot_count}
              </PropertyItem>
            </PropertyList>
          </section>
        </ScrollArea>

        <SheetFooter className="flex-row flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/20 px-6 py-4">
          <div className="flex items-center gap-1">
            {canPing && (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={isPinging}
                onClick={() => onPingSite(site)}
              >
                {showPingSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('sites.ping')}
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={isBusy}
              onClick={() => onArchiveToggle(site)}
            >
              <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} data-icon="inline-start" />
              {site.archived_at ? t('sites.unarchive') : t('sites.archive')}
            </Button>
            <DisabledTooltipWrapper reason={getShareSiteDisabledReason(site, t)}>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                data-testid="inspector-share-site-btn"
                disabled={isBusy || !canShareSite(site)}
                onClick={() => onShareSite(site)}
              >
                <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('share.copy_link')}
              </Button>
            </DisabledTooltipWrapper>
          </div>

          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="inspector-edit-site-btn"
            onClick={() => {
              onClose();
              onEditSite(site);
            }}
          >
            <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('sites.settings')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
};
