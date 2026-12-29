import React, { useEffect, useRef } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArchiveIcon,
  ArrowUpRight01Icon,
  Copy01Icon,
  Database01Icon,
  Delete02Icon,
  Folder01Icon,
  InboxIcon,
  Link01Icon,
  MoreHorizontalIcon,
  PencilEdit01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { classifyError } from '@/api';
import { SITE_DRAG_MIME } from '@/components/SiteGroupTree';
import { ContainerBadgeIcon, OsIcon } from '@/components/sites/OsIcon';
import { RuntimeIcon } from '@/components/sites/RuntimeIcon';
import {
  renderCustomHeadersBadge,
  renderProxyBadge,
  renderStatusBadge,
  renderTLSBadge,
} from '@/components/sites/siteBadges';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { formatErrorMessage } from '@/lib/errors';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { resolveSiteOsDisplay } from '@/lib/site/siteOs';
import { resolveSiteRuntimeDisplay } from '@/lib/site/siteRuntime';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { canShareSite, getShareSiteDisabledReason } from '@/lib/site/siteShare';
import { hasTrafficProfileDrift, shortContractHash } from '@/lib/traffic/trafficProfile';
import { DEFAULT_GROUP_ID, type Site } from '@/types';

function attachSiteDragPreview(dataTransfer: DataTransfer, label: string): void {
  if (typeof document === 'undefined' || typeof dataTransfer.setDragImage !== 'function') {
    return;
  }
  const ghost = document.createElement('div');
  ghost.textContent = label;
  ghost.style.position = 'fixed';
  ghost.style.top = '-9999px';
  ghost.style.left = '-9999px';
  ghost.style.maxWidth = '240px';
  ghost.style.overflow = 'hidden';
  ghost.style.textOverflow = 'ellipsis';
  ghost.style.whiteSpace = 'nowrap';
  ghost.style.padding = '4px 12px';
  ghost.style.borderRadius = 'var(--radius)';
  ghost.style.border = '1px solid var(--border)';
  ghost.style.background = 'var(--popover)';
  ghost.style.color = 'var(--popover-foreground)';
  ghost.style.fontSize = '12px';
  ghost.style.fontWeight = '500';
  ghost.style.boxShadow = '0 6px 16px rgba(0, 0, 0, 0.14)';
  ghost.style.pointerEvents = 'none';
  document.body.appendChild(ghost);
  dataTransfer.setDragImage(ghost, 12, 12);
  window.requestAnimationFrame(() => {
    ghost.remove();
  });
}

interface Props {
  sites: Site[];
  allSites?: Site[];
  scrollResetKey?: string;
  openSiteIds: Set<string>;
  selectedSiteIds: Set<string>;
  inspectedSiteId: string | null;
  allVisibleSelected: boolean;
  someVisibleSelected: boolean;
  pingingIds: Set<string>;
  showPingingSpinner: boolean;
  siteRttMs: Record<string, number>;
  busySiteId: string | null;
  deleting: boolean;
  showGroupBadgeInRows: boolean;
  groupPathById: Map<string, string>;
  onToggleVisibleSelection: (checked: boolean) => void;
  onToggleSiteSelection: (siteId: string, checked: boolean) => void;
  onInspectSite: (site: Site) => void;
  onEnterSite: (site: Site) => void;
  onEnterSiteCached: (site: Site) => void;
  onSelectGroup: (groupId: string) => void;
  onCopyEndpoint: (endpoint: string) => void;
  onPingSite: (site: Site) => void;
  onShareSite: (site: Site) => void;
  onEditSite: (site: Site) => void;
  onArchiveToggle: (site: Site) => void;
  onRequestDelete: (site: Site) => void;
}

export const SitesTable: React.FC<Props> = ({
  sites,
  allSites,
  scrollResetKey,
  openSiteIds,
  selectedSiteIds,
  inspectedSiteId,
  allVisibleSelected,
  someVisibleSelected,
  pingingIds,
  showPingingSpinner,
  siteRttMs,
  busySiteId,
  deleting,
  showGroupBadgeInRows,
  groupPathById,
  onToggleVisibleSelection,
  onToggleSiteSelection,
  onInspectSite,
  onEnterSite,
  onEnterSiteCached,
  onSelectGroup,
  onCopyEndpoint,
  onPingSite,
  onShareSite,
  onEditSite,
  onArchiveToggle,
  onRequestDelete,
}) => {
  const { t, locale } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const clickTimerRef = useRef<number | null>(null);
  const viewportRef = useRef<HTMLElement | null>(null);

  const cancelPendingRowClick = () => {
    if (clickTimerRef.current !== null) {
      window.clearTimeout(clickTimerRef.current);
      clickTimerRef.current = null;
    }
  };

  useEffect(() => cancelPendingRowClick, []);

  useEffect(() => {
    if (viewportRef.current) {
      viewportRef.current.scrollTop = 0;
    }
  }, [scrollResetKey]);

  return (
    <ScrollArea
      orientation="both"
      padRight={false}
      className="min-h-0 min-w-0 flex-1"
      viewportRef={viewportRef}
      viewportClassName="pb-4"
      viewportProps={{ 'data-testid': 'sites-table-scroll' }}
    >
      <TooltipGroup side="top" sideOffset={4}>
        <Table data-testid="sites-table" containerClassName="overflow-visible">
          <TableHeader sticky className="z-20 bg-background shadow-[0_1px_0_var(--border)]">
            <TableRow className="hover:bg-transparent">
              <TableHead className="w-9 bg-background pl-2 pr-1">
                <Checkbox
                  aria-label={t('sites.select_all_aria')}
                  data-testid="sites-select-all"
                  checked={allVisibleSelected}
                  indeterminate={someVisibleSelected}
                  onCheckedChange={(checked) => onToggleVisibleSelection(checked)}
                />
              </TableHead>
              <TableHead className="bg-background">{t('sites.col_site')}</TableHead>
              <TableHead className="bg-background">{t('sites.col_runtime')}</TableHead>
              <TableHead className="bg-background">{t('sites.col_os')}</TableHead>
              <TableHead className="bg-background">{t('sites.col_transport')}</TableHead>
              <TableHead className="bg-background">{t('sites.col_status')}</TableHead>
              <TableHead align="end" className="bg-background">
                {t('sites.col_activity')}
              </TableHead>
              <TableHead
                align="end"
                className="sticky top-0 right-0 z-20 bg-background ps-3 pe-4 shadow-[var(--shadow-sticky-col)]"
              >
                {t('sites.col_actions')}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {sites.map((st) => {
              const isOpen = openSiteIds.has(st.id);
              const isInspected = inspectedSiteId === st.id;
              const isPinging = pingingIds.has(st.id);
              const isRowBusy = busySiteId === st.id || deleting;
              const canPing = !st.archived_at && Boolean(st.endpoint) && st.credential_bound;
              const rtt = siteRttMs[st.id];
              const runtimeInfo = resolveSiteRuntimeDisplay(
                st,
                getRuntimeMeta(st.runtime, t).label
              );
              const osInfo = resolveSiteOsDisplay(st);

              const groupId = st.group_id || DEFAULT_GROUP_ID;
              const groupPath =
                groupPathById.get(groupId) ||
                (groupId === DEFAULT_GROUP_ID ? defaultGroupLabel : st.group_name) ||
                defaultGroupLabel;

              let snapshotLabel = `${st.snapshot_count} ${t('sites.snapshot_many')}`;
              if (st.snapshot_count === 0) snapshotLabel = t('sites.snapshot_zero');
              else if (st.snapshot_count === 1) snapshotLabel = t('sites.snapshot_one');

              return (
                <TableRow
                  key={st.id}
                  tabIndex={0}
                  draggable
                  onDragStart={(e) => {
                    cancelPendingRowClick();
                    window.getSelection()?.removeAllRanges();
                    e.dataTransfer.setData(SITE_DRAG_MIME, st.id);
                    e.dataTransfer.setData('text/plain', st.id);
                    e.dataTransfer.effectAllowed = 'move';
                    attachSiteDragPreview(e.dataTransfer, st.name);
                  }}
                  data-testid={`site-row-${st.id}`}
                  data-state={isOpen || isInspected ? 'selected' : undefined}
                  className={cn(
                    'group cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50',
                    isOpen && 'bg-sidebar-primary/[0.03]',
                    isInspected && 'bg-muted/50'
                  )}
                  onClick={(e) => {
                    if (e.detail >= 2) {
                      cancelPendingRowClick();
                      return;
                    }
                    cancelPendingRowClick();
                    clickTimerRef.current = window.setTimeout(() => {
                      clickTimerRef.current = null;
                      onInspectSite(st);
                    }, 180);
                  }}
                  onDoubleClick={() => {
                    cancelPendingRowClick();
                    onEnterSite(st);
                  }}
                  onKeyDown={(e) => {
                    if (e.target !== e.currentTarget) return;
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      cancelPendingRowClick();
                      onEnterSite(st);
                    } else if (e.key === ' ') {
                      e.preventDefault();
                      cancelPendingRowClick();
                      onInspectSite(st);
                    }
                  }}
                >
                  <TableCell
                    className="pl-2 pr-1"
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                  >
                    <Checkbox
                      aria-label={t('sites.select_site_aria', { name: st.name })}
                      data-testid={`site-select-${st.id}`}
                      checked={selectedSiteIds.has(st.id)}
                      onCheckedChange={(checked) => onToggleSiteSelection(st.id, checked)}
                    />
                  </TableCell>
                  <TableCell className="pl-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <TruncatedTooltip
                        className="max-w-56 font-medium text-foreground"
                        content={st.name}
                      >
                        {st.name}
                      </TruncatedTooltip>
                      {isOpen && (
                        <span
                          className="inline-flex items-center gap-1 text-2xs font-medium text-sidebar-primary"
                          data-testid={`site-window-open-${st.id}`}
                        >
                          <span
                            aria-hidden="true"
                            className="size-2 rounded-full bg-sidebar-primary"
                          />
                          {t('common.open')}
                        </span>
                      )}
                      {showGroupBadgeInRows && (
                        <TooltipLabel
                          content={t('sites.filter_group_tooltip', { group: groupPath })}
                        >
                          <button
                            type="button"
                            data-testid={`site-group-badge-${st.id}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              onSelectGroup(groupId);
                            }}
                            className="inline-flex items-center gap-1 text-2xs text-muted-foreground transition-colors hover:text-foreground"
                          >
                            <HugeiconsIcon
                              icon={groupId === DEFAULT_GROUP_ID ? InboxIcon : Folder01Icon}
                              strokeWidth={2}
                              className="size-3 shrink-0"
                            />
                            <span className="max-w-40 truncate">{groupPath}</span>
                          </button>
                        </TooltipLabel>
                      )}
                    </div>
                    {st.endpoint && (
                      <div className="mt-1 flex items-center gap-1">
                        <TruncatedTooltip
                          className="max-w-xs font-mono text-2xs text-muted-foreground"
                          content={st.endpoint}
                        >
                          {st.endpoint}
                        </TruncatedTooltip>
                        <TooltipLabel content={t('sites.copy_endpoint')}>
                          <button
                            type="button"
                            aria-label={t('sites.copy_endpoint')}
                            className="text-muted-foreground/70 hover:text-foreground"
                            onClick={(e) => {
                              e.stopPropagation();
                              onCopyEndpoint(st.endpoint);
                            }}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                          </button>
                        </TooltipLabel>
                      </div>
                    )}
                  </TableCell>
                  <TableCell>
                    {runtimeInfo.tooltip ? (
                      <TooltipLabel content={runtimeInfo.tooltip} touchBehavior="tap">
                        <span
                          tabIndex={0}
                          className="inline-flex max-w-44 items-center gap-2 rounded-sm text-xs text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                          data-testid={`site-runtime-${st.id}`}
                        >
                          <RuntimeIcon runtime={runtimeInfo.runtime} />
                          <span className="truncate">{runtimeInfo.label}</span>
                        </span>
                      </TooltipLabel>
                    ) : (
                      <span
                        className="inline-flex max-w-44 items-center gap-2 text-xs text-foreground"
                        data-testid={`site-runtime-${st.id}`}
                      >
                        <RuntimeIcon runtime={runtimeInfo.runtime} />
                        <TruncatedTooltip className="max-w-36" content={runtimeInfo.label}>
                          {runtimeInfo.label}
                        </TruncatedTooltip>
                      </span>
                    )}
                  </TableCell>
                  <TableCell>
                    {osInfo.detected ? (
                      <div className="flex flex-col gap-1">
                        {osInfo.tooltip ? (
                          <TooltipLabel content={osInfo.tooltip} touchBehavior="tap">
                            <span
                              tabIndex={0}
                              className="inline-flex max-w-44 items-center gap-2 rounded-sm text-xs text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid={`site-os-${st.id}`}
                            >
                              <OsIcon family={osInfo.family} />
                              <span className="truncate">{osInfo.label}</span>
                            </span>
                          </TooltipLabel>
                        ) : (
                          <span
                            className="inline-flex max-w-44 items-center gap-2 text-xs text-foreground"
                            data-testid={`site-os-${st.id}`}
                          >
                            <OsIcon family={osInfo.family} />
                            <TruncatedTooltip className="max-w-36" content={osInfo.label}>
                              {osInfo.label}
                            </TruncatedTooltip>
                          </span>
                        )}
                        {osInfo.isContainer && (
                          <span
                            className="inline-flex w-fit items-center gap-1 rounded-sm bg-status-info-subtle px-2 py-0 text-3xs leading-4 font-medium text-status-info-fg"
                            data-testid={`site-container-${st.id}`}
                            data-container-kind={osInfo.containerKind}
                          >
                            <ContainerBadgeIcon kind={osInfo.containerKind} />
                            <span>{osInfo.containerLabel || t('diag.container_fallback')}</span>
                          </span>
                        )}
                      </div>
                    ) : (
                      <span
                        className="text-xs text-muted-foreground"
                        data-testid={`site-os-${st.id}`}
                      >
                        {t('sites.os_pending')}
                      </span>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        {renderTLSBadge(st, t)}
                        {st.active_transport &&
                          st.active_transport !== 'unary_http' &&
                          st.protocol !== 'ws' &&
                          st.protocol !== 'wss' && (
                            <span
                              className="rounded-sm bg-primary/15 px-2 py-1 font-mono text-3xs font-medium text-primary"
                              data-testid={`site-active-transport-${st.id}`}
                            >
                              {st.active_transport === 'websocket'
                                ? t('sites.transport_websocket')
                                : st.active_transport === 'grpc_stream'
                                  ? t('sites.transport_grpc_stream')
                                  : st.active_transport === 'http_duplex'
                                    ? t('sites.transport_http_duplex')
                                    : st.active_transport}
                            </span>
                          )}
                        {st.traffic_profile?.name && (
                          <TooltipLabel
                            content={`${st.traffic_profile.name}${st.traffic_profile_hash ? ` · #${shortContractHash(st.traffic_profile_hash)}` : ''}`}
                            touchBehavior="tap"
                          >
                            <span
                              tabIndex={0}
                              className="max-w-36 truncate rounded-sm text-xs text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid={`site-traffic-profile-${st.id}`}
                            >
                              · {st.traffic_profile.name}
                            </span>
                          </TooltipLabel>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        {hasTrafficProfileDrift(st) && (
                          <TooltipLabel
                            content={t('sites.profile_drift_tooltip', {
                              active: shortContractHash(st.traffic_profile_hash),
                              deployed: shortContractHash(st.deployed_traffic_hash),
                            })}
                            touchBehavior="tap"
                          >
                            <span
                              tabIndex={0}
                              className="inline-flex w-fit items-center rounded-sm bg-status-warn-subtle px-2 py-1 text-3xs font-medium text-status-warn-fg outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid={`site-profile-drift-${st.id}`}
                            >
                              {t('sites.profile_drift')}
                            </span>
                          </TooltipLabel>
                        )}
                        {renderProxyBadge(st, t, allSites ?? sites)}
                        {renderCustomHeadersBadge(st, t)}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-col gap-1">
                      <div className="flex items-center justify-between gap-2">
                        {renderStatusBadge(st, t)}
                        {rtt !== undefined && st.status === 'connected' && (
                          <span
                            className="font-mono text-2xs tabular-nums text-status-ok"
                            data-testid={`site-rtt-${st.id}`}
                          >
                            {rtt}
                            {'\u00A0'}ms
                          </span>
                        )}
                      </div>
                      {st.last_error &&
                        (() => {
                          const errInfo = classifyError(st.last_error, locale);
                          return (
                            <TooltipLabel
                              content={formatErrorMessage(errInfo, locale)}
                              touchBehavior="tap"
                            >
                              <span
                                tabIndex={0}
                                className="max-w-44 truncate rounded-sm text-2xs text-destructive outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              >
                                {errInfo.title}
                              </span>
                            </TooltipLabel>
                          );
                        })()}
                    </div>
                  </TableCell>
                  <TableCell align="end">
                    <TooltipLabel
                      content={
                        st.last_connected_at ? formatLocalDateTime(st.last_connected_at) : undefined
                      }
                      touchBehavior="tap"
                    >
                      <div
                        tabIndex={st.last_connected_at ? 0 : undefined}
                        className="ms-auto w-fit rounded-sm text-2xs tabular-nums text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {formatRelativeTime(st.last_connected_at, locale)}
                      </div>
                    </TooltipLabel>
                    <TooltipLabel
                      content={
                        st.latest_snapshot_at
                          ? formatLocalDateTime(st.latest_snapshot_at)
                          : undefined
                      }
                      touchBehavior="tap"
                    >
                      <div
                        tabIndex={st.latest_snapshot_at ? 0 : undefined}
                        className="ms-auto w-fit rounded-sm text-2xs tabular-nums text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {snapshotLabel}
                      </div>
                    </TooltipLabel>
                  </TableCell>
                  <TableCell
                    align="end"
                    className={cn(
                      'sticky right-0 z-10 ps-3 pe-4 shadow-[var(--shadow-sticky-col)] transition-colors',
                      isOpen || isInspected
                        ? 'bg-muted'
                        : 'bg-background group-hover:bg-[color-mix(in_oklab,var(--muted)_50%,var(--background))] group-has-aria-expanded:bg-[color-mix(in_oklab,var(--muted)_50%,var(--background))]'
                    )}
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                  >
                    <div className="flex items-center justify-end gap-1">
                      <Button
                        size="xs"
                        variant={isOpen ? 'outline' : 'default'}
                        data-testid={`enter-site-${st.id}`}
                        onClick={() => onEnterSite(st)}
                      >
                        {isOpen ? t('sites.focus') : t('sites.enter_site')}
                        <HugeiconsIcon
                          icon={ArrowUpRight01Icon}
                          strokeWidth={2}
                          data-icon="inline-end"
                        />
                      </Button>
                      <DropdownMenu>
                        {isRowBusy ? (
                          <DisabledTooltipWrapper reason={t('sites.row_busy_hint')}>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              aria-label={`${t('sites.more_actions')}: ${st.name}`}
                              data-testid={`site-actions-menu-${st.id}`}
                              disabled
                            >
                              {isPinging && showPingingSpinner ? (
                                <Spinner className="size-3" />
                              ) : (
                                <HugeiconsIcon icon={MoreHorizontalIcon} strokeWidth={2} />
                              )}
                            </Button>
                          </DisabledTooltipWrapper>
                        ) : (
                          <TooltipLabel content={t('sites.more_actions')}>
                            <DropdownMenuTrigger
                              render={
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  aria-label={`${t('sites.more_actions')}: ${st.name}`}
                                  data-testid={`site-actions-menu-${st.id}`}
                                />
                              }
                            >
                              {isPinging && showPingingSpinner ? (
                                <Spinner className="size-3" />
                              ) : (
                                <HugeiconsIcon icon={MoreHorizontalIcon} strokeWidth={2} />
                              )}
                            </DropdownMenuTrigger>
                          </TooltipLabel>
                        )}
                        <DropdownMenuContent align="end" className="w-max min-w-44">
                          <DropdownMenuItem
                            className="whitespace-nowrap"
                            data-testid={`open-cached-site-${st.id}`}
                            onClick={() => onEnterSiteCached(st)}
                          >
                            <HugeiconsIcon icon={Database01Icon} strokeWidth={2} />
                            {t('sites.open_cached_mode')}
                          </DropdownMenuItem>
                          <DisabledTooltipWrapper reason={getShareSiteDisabledReason(st, t)}>
                            <DropdownMenuItem
                              className="whitespace-nowrap"
                              data-testid={`share-site-${st.id}`}
                              disabled={isRowBusy || !canShareSite(st)}
                              onClick={() => onShareSite(st)}
                            >
                              <HugeiconsIcon icon={Link01Icon} strokeWidth={2} />
                              {t('share.copy_link')}
                            </DropdownMenuItem>
                          </DisabledTooltipWrapper>
                          <DropdownMenuSeparator />
                          {canPing && (
                            <DropdownMenuItem
                              className="whitespace-nowrap"
                              data-testid={`ping-site-${st.id}`}
                              disabled={isPinging}
                              onClick={() => onPingSite(st)}
                            >
                              <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} />
                              {t('sites.ping')}
                            </DropdownMenuItem>
                          )}
                          <DropdownMenuItem
                            className="whitespace-nowrap"
                            data-testid={`edit-site-${st.id}`}
                            disabled={isRowBusy}
                            onClick={() => onEditSite(st)}
                          >
                            <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                            {t('sites.settings')}
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            className="whitespace-nowrap"
                            data-testid={`archive-site-${st.id}`}
                            disabled={isRowBusy}
                            onClick={() => onArchiveToggle(st)}
                          >
                            <HugeiconsIcon icon={ArchiveIcon} strokeWidth={2} />
                            {st.archived_at ? t('sites.unarchive') : t('sites.archive')}
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem
                            variant="destructive"
                            className="whitespace-nowrap"
                            data-testid={`delete-site-${st.id}`}
                            disabled={isRowBusy}
                            onClick={() => onRequestDelete(st)}
                          >
                            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                            {t('sites.delete')}
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </div>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </TooltipGroup>
    </ScrollArea>
  );
};
