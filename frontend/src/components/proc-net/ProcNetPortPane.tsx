import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  Link01Icon,
  NetworkIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import {
  formatEndpoint,
  stateBadgeClass,
  type PortRowItem,
  type PortStateFilter,
} from '@/components/proc-net/procNetHelpers';
import {
  nextTableRowIndex,
  portDiffKey,
  type PortSortKey,
  type SnapshotDiffResult,
  type SortDir,
} from '@/components/proc-net/procNetState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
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
import { TooltipLabel } from '@/components/ui/tooltip';
import type { ScrollToRowOptions } from '@/hooks/useVirtualTableRows';
import { useI18n } from '@/lib/i18n';
import type { VirtualRowLayout } from '@/lib/virtualTable';
import {
  formatProcessTagRuleLabel,
  processTagBadgeClass,
  processTagDotClass,
  type ProcessTagRule,
} from '@/lib/process/processTagRules';
import type { ProcNetMode } from '@/types';

interface ProcNetPortPaneProps {
  totalShownPorts: number;
  portStateFilter: PortStateFilter;
  portStateCounts: Record<PortStateFilter, number>;
  onPortStateFilterChange: (next: PortStateFilter) => void;
  offlineCachedMode: boolean;
  loadingMode: ProcNetMode | null;
  showSpinner: boolean;
  onRefreshNet: () => void;
  portQuery: string;
  onPortQueryChange: (value: string) => void;
  portViewportCallbackRef: (el: HTMLElement | null) => void;
  portTbodyRef: React.RefObject<HTMLTableSectionElement | null>;
  portVirtualLayout: VirtualRowLayout;
  portTableItemsCount: number;
  visiblePortTableItems: PortRowItem[];
  portTableItemsRef: React.RefObject<PortRowItem[]>;
  portRowRefs: React.RefObject<Map<string, HTMLTableRowElement>>;
  scrollToPortRow: (index: number, opts?: ScrollToRowOptions) => void;
  hasActivePortFilters: boolean;
  onClearPortFilters: () => void;
  portSortKey: PortSortKey;
  portSortDir: SortDir;
  onTogglePortSort: (key: Exclude<PortSortKey, 'default'>) => void;
  selectedPid: number | null;
  rovingPortId: string | null;
  onFocusPortRow: (rowKey: string) => void;
  onSelectPort: (pid: number, forceJumpToProc?: boolean) => void;
  snapshotDiff: SnapshotDiffResult | null;
  siteEndpointPort: number | null;
  tagsByPid: Map<number, ProcessTagRule[]>;
}

export const ProcNetPortPane: React.FC<ProcNetPortPaneProps> = ({
  totalShownPorts,
  portStateFilter,
  portStateCounts,
  onPortStateFilterChange,
  offlineCachedMode,
  loadingMode,
  showSpinner,
  onRefreshNet,
  portQuery,
  onPortQueryChange,
  portViewportCallbackRef,
  portTbodyRef,
  portVirtualLayout,
  portTableItemsCount,
  visiblePortTableItems,
  portTableItemsRef,
  portRowRefs,
  scrollToPortRow,
  hasActivePortFilters,
  onClearPortFilters,
  portSortKey,
  portSortDir,
  onTogglePortSort,
  selectedPid,
  rovingPortId,
  onFocusPortRow,
  onSelectPort,
  snapshotDiff,
  siteEndpointPort,
  tagsByPid,
}) => {
  const { t } = useI18n();

  return (
    <section
      className="@container flex min-h-[160px] min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-card"
      data-testid="procnet-port-panel"
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={NetworkIcon}
            strokeWidth={2}
            className="size-4 text-muted-foreground"
          />
          <h2 className="font-heading text-xs font-semibold text-foreground">
            {t('procnet.panel_ports')}
          </h2>
          <Badge
            variant="secondary"
            className="font-mono text-2xs tabular-nums"
            data-testid="procnet-port-count"
          >
            {totalShownPorts}
          </Badge>
        </div>

        <div className="flex flex-wrap items-center gap-1">
          <div
            role="group"
            aria-label={t('procnet.port_state_filter_aria')}
            className="inline-flex items-center rounded-lg border border-border bg-muted/50 p-0"
          >
            {(['all', 'LISTEN', 'ESTABLISHED'] as PortStateFilter[]).map((st) => {
              const isActive = portStateFilter === st;
              const countValue = portStateCounts[st];
              return (
                <Button
                  key={st}
                  type="button"
                  size="xs"
                  variant="ghost"
                  aria-pressed={isActive}
                  className={cn(
                    'shrink-0 whitespace-nowrap',
                    isActive &&
                      'bg-background font-semibold text-foreground shadow-xs hover:bg-background'
                  )}
                  onClick={() => onPortStateFilterChange(st)}
                >
                  <span>
                    {st === 'all'
                      ? t('procnet.state_all')
                      : st === 'LISTEN'
                        ? t('procnet.state_listen')
                        : t('procnet.state_established')}
                  </span>
                  <span className="font-mono text-2xs text-muted-foreground tabular-nums">
                    {countValue}
                  </span>
                </Button>
              );
            })}
          </div>
          {!offlineCachedMode && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              className="shrink-0 whitespace-nowrap"
              disabled={loadingMode !== null}
              onClick={onRefreshNet}
              data-testid="procnet-refresh-net-btn"
            >
              {showSpinner && loadingMode === 'net' ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
              )}
              <span>{t('procnet.refresh_net')}</span>
            </Button>
          )}
        </div>
      </div>

      <div className="flex shrink-0 items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-1">
        <div className="relative min-w-0 flex-1">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="size-4 pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            size="sm"
            value={portQuery}
            onChange={(e) => onPortQueryChange(e.target.value)}
            placeholder={t('procnet.search_port_placeholder')}
            aria-label={t('procnet.search_port_placeholder')}
            className={cn('pl-8 text-xs', portQuery && 'pr-8')}
            data-testid="procnet-port-search"
          />
          {portQuery && (
            <button
              type="button"
              aria-label={t('procnet.clear_search')}
              data-testid="procnet-port-search-clear"
              onClick={() => onPortQueryChange('')}
              className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
            </button>
          )}
        </div>
      </div>

      <ScrollArea
        orientation="both"
        padRight={false}
        className="min-h-0 flex-1"
        viewportRef={portViewportCallbackRef}
        viewportClassName="pb-4"
        viewportProps={{ 'data-testid': 'procnet-port-scroll' }}
      >
        {portTableItemsCount === 0 ? (
          <EmptyState
            size="row"
            announce
            title={t('procnet.empty_ports')}
            actions={
              hasActivePortFilters
                ? [
                    {
                      label: t('procnet.clear_filters'),
                      variant: 'ghost',
                      onClick: onClearPortFilters,
                    },
                  ]
                : undefined
            }
          />
        ) : (
          <Table role="grid" className="w-full" containerClassName="overflow-visible">
            <TableHeader className="sticky top-0 z-20 bg-card shadow-[0_1px_0_var(--border)]">
              <TableRow>
                <TableHead
                  className="w-12 ps-2 pe-1"
                  aria-sort={
                    portSortKey === 'protocol'
                      ? portSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onTogglePortSort('protocol')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_proto')}</span>
                    {portSortKey === 'protocol' && (
                      <HugeiconsIcon
                        icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="px-2"
                  aria-sort={
                    portSortKey === 'local'
                      ? portSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onTogglePortSort('local')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_local')}</span>
                    {portSortKey === 'local' && (
                      <HugeiconsIcon
                        icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="px-2"
                  aria-sort={
                    portSortKey === 'remote'
                      ? portSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onTogglePortSort('remote')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_remote')}</span>
                    {portSortKey === 'remote' && (
                      <HugeiconsIcon
                        icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="px-2 whitespace-nowrap"
                  aria-sort={
                    portSortKey === 'state'
                      ? portSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onTogglePortSort('state')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_state')}</span>
                    {portSortKey === 'state' && (
                      <HugeiconsIcon
                        icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="sticky top-0 right-0 z-20 bg-card ps-2 pe-4 text-right whitespace-nowrap shadow-[var(--shadow-sticky-col)]"
                  aria-sort={
                    portSortKey === 'pid'
                      ? portSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onTogglePortSort('pid')}
                    className="ml-auto inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_pid_link')}</span>
                    {portSortKey === 'pid' && (
                      <HugeiconsIcon
                        icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody ref={portTbodyRef}>
              {portVirtualLayout.topSpacerHeight > 0 && (
                <tr aria-hidden="true" className="border-0">
                  <td
                    colSpan={5}
                    style={{ height: portVirtualLayout.topSpacerHeight, padding: 0 }}
                  />
                </tr>
              )}
              {visiblePortTableItems.map((item, offset) => {
                const rowIdx = portVirtualLayout.startIndex + offset;
                const { port, rowKey } = item;
                const localEndpoint = formatEndpoint(port.local_addr, port.local_port);
                const remoteEndpoint = formatEndpoint(port.remote_addr, port.remote_port);
                if (item.kind === 'exited') {
                  return (
                    <TableRow
                      key={rowKey}
                      ref={(el) => {
                        if (el) portRowRefs.current.set(rowKey, el);
                        else portRowRefs.current.delete(rowKey);
                      }}
                      data-vrow-id={rowKey}
                      data-testid={`procnet-port-diff-exited-${port.local_port}-${port.pid}`}
                      className="bg-status-danger-subtle/40 text-muted-foreground opacity-80"
                    >
                      <TableCell className="ps-3 pe-2 py-2 font-mono text-2xs uppercase line-through">
                        {port.protocol}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono text-xs" title={localEndpoint}>
                        <div className="flex min-w-0 flex-col gap-1">
                          <span className="min-w-0 truncate line-through">{localEndpoint}</span>
                          <div>
                            <Badge
                              variant="outline"
                              className="h-5 shrink-0 border-status-danger-border bg-status-danger-subtle px-2 py-0 font-mono text-2xs font-medium whitespace-nowrap text-status-danger-fg"
                            >
                              {t('procnet.diff_badge_exited')}
                            </Badge>
                          </div>
                        </div>
                      </TableCell>
                      <TableCell
                        className="px-2 py-2 font-mono text-2xs whitespace-nowrap line-through"
                        title={remoteEndpoint}
                      >
                        {remoteEndpoint}
                      </TableCell>
                      <TableCell className="px-2 py-2 font-mono text-2xs line-through">
                        {port.state}
                      </TableCell>
                      <TableCell className="sticky right-0 z-10 bg-card ps-2 pe-4 py-2 text-right font-mono text-2xs line-through shadow-[var(--shadow-sticky-col)]">
                        {port.pid > 0
                          ? `${port.pid}${port.process ? ` · ${port.process}` : ''}`
                          : t('procnet.unknown_pid')}
                      </TableCell>
                    </TableRow>
                  );
                }
                const isSelected = selectedPid !== null && port.pid === selectedPid;
                const portProcTags = port.pid > 0 ? (tagsByPid.get(port.pid) ?? []) : [];
                const topPortTag = portProcTags[0];
                return (
                  <TableRow
                    key={rowKey}
                    ref={(el) => {
                      if (el) portRowRefs.current.set(rowKey, el);
                      else portRowRefs.current.delete(rowKey);
                    }}
                    data-vrow-id={rowKey}
                    tabIndex={rovingPortId === rowKey ? 0 : -1}
                    aria-selected={isSelected}
                    onFocus={() => onFocusPortRow(rowKey)}
                    onClick={() => onSelectPort(port.pid)}
                    onKeyDown={(ev) => {
                      if (ev.target !== ev.currentTarget) return;
                      if (ev.key === 'Enter' || ev.key === ' ') {
                        ev.preventDefault();
                        if (port.pid > 0) onSelectPort(port.pid);
                        return;
                      }
                      const items = portTableItemsRef.current;
                      const nextIdx = nextTableRowIndex(rowIdx, ev.key, items.length);
                      if (nextIdx !== null && nextIdx !== rowIdx) {
                        ev.preventDefault();
                        const nextKey = items[nextIdx].rowKey;
                        onFocusPortRow(nextKey);
                        if (!portRowRefs.current.has(nextKey)) {
                          scrollToPortRow(nextIdx, { align: 'center', flush: true });
                        }
                        portRowRefs.current.get(nextKey)?.focus();
                      }
                    }}
                    data-testid={`procnet-port-row-${port.local_port}-${port.pid}`}
                    data-selected={isSelected ? 'true' : 'false'}
                    className={cn(
                      'transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                      port.pid > 0 && 'cursor-pointer',
                      isSelected && 'bg-primary/12 hover:bg-primary/15'
                    )}
                  >
                    <TableCell
                      role="gridcell"
                      className="ps-2 pe-1 py-2 font-mono text-2xs uppercase text-muted-foreground whitespace-nowrap"
                    >
                      {port.protocol}
                    </TableCell>
                    <TableCell
                      role="gridcell"
                      className="max-w-[140px] px-2 py-2 font-mono text-xs font-medium text-foreground @[560px]:max-w-[200px]"
                      title={localEndpoint}
                    >
                      <div className="flex min-w-0 flex-col gap-1">
                        <span className="truncate whitespace-nowrap">{localEndpoint}</span>
                        {(snapshotDiff?.addedPortKeys.has(portDiffKey(port)) ||
                          (siteEndpointPort !== null && port.local_port === siteEndpointPort)) && (
                          <div className="flex flex-wrap items-center gap-1">
                            {snapshotDiff?.addedPortKeys.has(portDiffKey(port)) && (
                              <Badge
                                variant="outline"
                                data-testid={`procnet-port-diff-new-${port.local_port}-${port.pid}`}
                                className="h-5 shrink-0 border-status-ok-border bg-status-ok-subtle px-2 py-0 font-mono text-2xs font-medium whitespace-nowrap text-status-ok-fg"
                              >
                                {t('procnet.diff_badge_new')}
                              </Badge>
                            )}
                            {siteEndpointPort !== null && port.local_port === siteEndpointPort && (
                              <TooltipLabel
                                content={t('procnet.endpoint_port_tooltip', {
                                  port: siteEndpointPort,
                                })}
                              >
                                <Badge
                                  variant="outline"
                                  data-testid="procnet-port-endpoint-badge"
                                  className="h-5 shrink-0 border-status-info-border bg-status-info-subtle px-2 py-0 font-sans text-2xs font-medium whitespace-nowrap text-status-info-fg"
                                >
                                  {t('procnet.endpoint_port_badge')}
                                </Badge>
                              </TooltipLabel>
                            )}
                          </div>
                        )}
                      </div>
                    </TableCell>
                    <TableCell
                      role="gridcell"
                      className="max-w-[116px] truncate px-2 py-2 font-mono text-2xs text-muted-foreground whitespace-nowrap @[560px]:max-w-[180px]"
                      title={remoteEndpoint}
                    >
                      {remoteEndpoint}
                    </TableCell>
                    <TableCell role="gridcell" className="px-2 py-2 whitespace-nowrap">
                      <Badge
                        variant="outline"
                        data-testid={`procnet-port-state-${port.local_port}-${port.pid}`}
                        className={cn('px-2 py-0 font-mono text-2xs', stateBadgeClass(port.state))}
                      >
                        {port.state}
                      </Badge>
                    </TableCell>
                    <TableCell
                      role="gridcell"
                      className={cn(
                        'sticky right-0 z-10 ps-2 pe-4 py-2 text-right whitespace-nowrap shadow-[var(--shadow-sticky-col)]',
                        isSelected
                          ? 'bg-[color-mix(in_oklab,var(--primary)_12%,var(--card))]'
                          : 'bg-card'
                      )}
                    >
                      {port.pid > 0 ? (
                        <button
                          type="button"
                          title={
                            portProcTags.length > 0
                              ? `${t('procnet.jump_to_proc', { pid: port.pid })} [${portProcTags.map((tag) => formatProcessTagRuleLabel(tag, t)).join(', ')}]`
                              : t('procnet.jump_to_proc', { pid: port.pid })
                          }
                          data-testid={`procnet-port-link-${port.pid}`}
                          onClick={(ev) => {
                            ev.stopPropagation();
                            onSelectPort(port.pid, true);
                          }}
                          className={cn(
                            'inline-flex max-w-[148px] items-center gap-1 rounded-md border px-2 py-1 font-mono text-2xs leading-none transition-colors @[560px]:max-w-[220px]',
                            isSelected
                              ? 'border-primary bg-primary text-primary-foreground'
                              : topPortTag &&
                                  (topPortTag.tone === 'danger' || topPortTag.tone === 'warn')
                                ? processTagBadgeClass(topPortTag.tone)
                                : 'border-status-info-border bg-status-info-subtle text-status-info-fg hover:bg-primary/20'
                          )}
                        >
                          {topPortTag ? (
                            <span
                              className={cn(
                                'size-2 shrink-0 rounded-full',
                                isSelected
                                  ? 'bg-primary-foreground'
                                  : processTagDotClass(topPortTag.tone)
                              )}
                            />
                          ) : (
                            <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-3" />
                          )}
                          <span className="truncate">
                            {port.pid}
                            {port.process ? ` · ${port.process}` : ''}
                          </span>
                        </button>
                      ) : (
                        <span className="font-mono text-2xs text-muted-foreground/60">
                          {t('procnet.unknown_pid')}
                        </span>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
              {portVirtualLayout.bottomSpacerHeight > 0 && (
                <tr aria-hidden="true" className="border-0">
                  <td
                    colSpan={5}
                    style={{ height: portVirtualLayout.bottomSpacerHeight, padding: 0 }}
                  />
                </tr>
              )}
            </TableBody>
          </Table>
        )}
      </ScrollArea>
    </section>
  );
};
