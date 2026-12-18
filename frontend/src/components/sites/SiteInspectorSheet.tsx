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
  Folder01Icon,
  PencilEdit01Icon,
  PuzzleIcon,
  Radar01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { classifyError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { renderStatusBadge, renderTLSBadge } from '@/components/sites/siteBadges';
import { Button } from '@/components/ui/button';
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
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { hasTrafficProfileDrift, shortContractHash } from '@/lib/trafficProfile';
import type { Site, SiteTab } from '@/types';

interface Props {
  site: Site | null;
  groupPath: string;
  isOpenWindow: boolean;
  rttMs?: number;
  isPinging: boolean;
  isBusy: boolean;
  onClose: () => void;
  onEnterSite: (site: Site, tab?: SiteTab, mode?: 'cached') => void;
  onPingSite: (site: Site) => void;
  onEditSite: (site: Site) => void;
  onArchiveToggle: (site: Site) => void;
  onCopyEndpoint: (endpoint: string) => void;
}

export const SiteInspectorSheet: React.FC<Props> = ({
  site,
  groupPath,
  isOpenWindow,
  rttMs,
  isPinging,
  isBusy,
  onClose,
  onEnterSite,
  onPingSite,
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
  ];

  return (
    <Sheet
      open={Boolean(site)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <SheetContent
        side="right"
        className="w-full gap-0 p-0 sm:max-w-md"
        data-testid="site-inspector-sheet"
      >
        <SheetHeader className="border-b border-border px-6 py-4 pr-8">
          <SheetTitle className="flex items-center gap-2">
            <span className="truncate">{site.name}</span>
          </SheetTitle>
          <SheetDescription className="flex flex-wrap items-center gap-2">
            <span>{runtimeMeta.fullLabel}</span>
            <span>·</span>
            <span>{groupPath}</span>
          </SheetDescription>
        </SheetHeader>

        <ScrollArea
          className="min-h-0 flex-1"
          viewportClassName="flex flex-col gap-6 px-6 py-4 text-xs"
          padContent={false}
        >
          {/* Status & Primary Entry */}
          <div className="flex flex-col gap-3 rounded-2xl border border-border bg-muted/20 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                {renderStatusBadge(site, t)}
                {rttMs !== undefined && site.status === 'connected' && (
                  <span className="font-mono text-[11px] tabular-nums text-status-ok">
                    {rttMs}
                    {'\u00A0'}ms
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="xs"
                  variant="outline"
                  className="whitespace-nowrap"
                  data-testid="inspector-open-cached-btn"
                  onClick={() => onEnterSite(site, undefined, 'cached')}
                >
                  <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('sites.open_cached_mode')}
                </Button>
                <Button
                  size="xs"
                  variant={isOpenWindow ? 'outline' : 'default'}
                  className="whitespace-nowrap"
                  data-testid="inspector-enter-site-btn"
                  onClick={() => onEnterSite(site)}
                >
                  {isOpenWindow ? t('sites.focus') : t('sites.inspector_open_workspace')}
                  <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} data-icon="inline-end" />
                </Button>
              </div>
            </div>

            <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
              <span className="text-[11px] text-muted-foreground">
                {t('sites.inspector_quick_tools')}
              </span>
              <TooltipGroup side="top" sideOffset={4} className="grid grid-cols-2 gap-2">
                {quickTools.map((tool) => (
                  <DisabledTooltipWrapper
                    key={tool.id}
                    reason={tool.disabled ? tool.disabledReason : undefined}
                    className="w-full"
                  >
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      className="w-full"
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
          </div>

          {/* Last Connection Error */}
          {errorInfo && (
            <div className="flex flex-col gap-2">
              <span className="font-medium text-foreground">{t('sites.inspector_last_error')}</span>
              <ErrorFeedbackPanel error={errorInfo} compact />
            </div>
          )}

          {/* Transport & Contract */}
          <div className="flex flex-col gap-2">
            <span className="font-medium text-foreground">
              {t('sites.inspector_transport_section')}
            </span>
            <dl className="grid grid-cols-[110px_1fr] gap-y-2 rounded-xl border border-border/80 bg-card p-4 select-text">
              <dt className="text-muted-foreground">{t('sites.inspector_endpoint')}</dt>
              <dd className="flex min-w-0 items-center gap-2">
                <TruncatedTooltip
                  className="font-mono text-foreground"
                  content={site.endpoint || '—'}
                >
                  {site.endpoint || '—'}
                </TruncatedTooltip>
                {site.endpoint && (
                  <TooltipLabel content={t('sites.copy_endpoint')}>
                    <button
                      type="button"
                      aria-label={t('sites.copy_endpoint')}
                      onClick={() => onCopyEndpoint(site.endpoint)}
                      className="shrink-0 text-muted-foreground hover:text-foreground"
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                    </button>
                  </TooltipLabel>
                )}
              </dd>

              <dt className="text-muted-foreground">{t('sites.inspector_tls')}</dt>
              <dd>{renderTLSBadge(site, t)}</dd>

              <dt className="text-muted-foreground">{t('sites.inspector_proxy')}</dt>
              <TruncatedTooltip
                as="dd"
                className="font-mono text-foreground"
                content={site.proxy_display || undefined}
              >
                {site.proxy_display || t('common.none')}
              </TruncatedTooltip>

              <dt className="text-muted-foreground">{t('sites.inspector_headers')}</dt>
              <dd className="font-mono text-foreground">
                {site.custom_header_names && site.custom_header_names.length > 0
                  ? site.custom_header_names.join(', ')
                  : t('common.none')}
              </dd>

              <dt className="text-muted-foreground">{t('sites.inspector_query_params')}</dt>
              <dd className="font-mono text-foreground">
                {site.custom_query_param_names && site.custom_query_param_names.length > 0
                  ? site.custom_query_param_names.join(', ')
                  : t('common.none')}
              </dd>

              <dt className="text-muted-foreground">{t('sites.inspector_profile')}</dt>
              <dd className="flex flex-wrap items-center gap-2 text-foreground">
                <span>{site.traffic_profile?.name || t('common.none')}</span>
                {drift && (
                  <span className="rounded-sm bg-status-warn/15 px-2 py-1 text-[10px] font-medium text-status-warn">
                    {t('sites.profile_drift')}
                  </span>
                )}
              </dd>

              {site.traffic_profile_hash && (
                <>
                  <dt className="text-muted-foreground">{t('sites.inspector_contract_hash')}</dt>
                  <dd className="font-mono text-[11px] text-muted-foreground">
                    {shortContractHash(site.traffic_profile_hash)}
                  </dd>
                </>
              )}
            </dl>
          </div>

          {/* Activity */}
          <div className="flex flex-col gap-2">
            <span className="font-medium text-foreground">
              {t('sites.inspector_activity_section')}
            </span>
            <dl className="grid grid-cols-[110px_1fr] gap-y-2 rounded-xl border border-border/80 bg-card p-4 select-text">
              <dt className="text-muted-foreground">{t('sites.inspector_last_connected')}</dt>
              <TooltipLabel
                content={
                  site.last_connected_at ? formatLocalDateTime(site.last_connected_at) : undefined
                }
                touchBehavior="tap"
              >
                <dd
                  tabIndex={site.last_connected_at ? 0 : undefined}
                  className="w-fit rounded-sm tabular-nums text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                >
                  {formatRelativeTime(site.last_connected_at, locale)}
                </dd>
              </TooltipLabel>

              <dt className="text-muted-foreground">{t('sites.inspector_snapshots')}</dt>
              <dd className="font-mono tabular-nums text-foreground">{site.snapshot_count}</dd>
            </dl>
          </div>
        </ScrollArea>

        <SheetFooter className="flex-row flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/20 px-6 py-4">
          <div className="flex items-center gap-2">
            {canPing && (
              <Button
                type="button"
                size="xs"
                variant="outline"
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
              size="xs"
              variant="outline"
              disabled={isBusy}
              onClick={() => onArchiveToggle(site)}
            >
              <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} data-icon="inline-start" />
              {site.archived_at ? t('sites.unarchive') : t('sites.archive')}
            </Button>
          </div>

          <Button
            type="button"
            size="xs"
            variant="default"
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
