import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  CpuIcon,
  Link01Icon,
  RefreshIcon,
  Search01Icon,
  Sorting05Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { EMPTY_PROC_TAGS } from '@/components/proc-net/procNetHelpers';
import { ProcNetProcessRow, type ProcRowItem } from '@/components/proc-net/ProcNetProcessRow';
import type {
  ProcNetLayoutMode,
  ProcSortKey,
  SnapshotDiffResult,
  SortDir,
} from '@/components/proc-net/procNetState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Kbd } from '@/components/ui/kbd';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Table, TableBody, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { VirtualRowLayout } from '@/lib/virtualTable';
import type { ProcessIdentification } from '@/lib/process/processSignatures';
import {
  formatProcessTagRuleLabel,
  processTagBadgeClass,
  processTagDotClass,
  type ProcessTagRule,
} from '@/lib/process/processTagRules';
import type { ProcessEntry, ProcNetMode } from '@/types';

interface ProcNetProcessPaneProps {
  effectiveLayout: ProcNetLayoutMode;
  splitRatio: number;
  totalShownProcesses: number;
  onOpenTagSettings?: () => void;
  offlineCachedMode: boolean;
  loadingMode: ProcNetMode | null;
  showSpinner: boolean;
  onRefreshProc: () => void;
  procSearchInputRef: React.RefObject<HTMLInputElement | null>;
  procQuery: string;
  onProcQueryChange: (value: string) => void;
  procSortKey: ProcSortKey;
  procSortDir: SortDir;
  onSetProcSortRisk: () => void;
  onToggleProcSort: (key: ProcSortKey) => void;
  anomalousCount: number;
  effectiveOnlyAnomalous: boolean;
  onToggleOnlyAnomalous: () => void;
  onlyWithPorts: boolean;
  onToggleOnlyWithPorts: () => void;
  tagHitCounts: Array<{ rule: ProcessTagRule; count: number }>;
  activeSelectedTagId: string | null;
  onSelectTagId: (id: string | null) => void;
  procViewportCallbackRef: (el: HTMLElement | null) => void;
  procTbodyRef: React.RefObject<HTMLTableSectionElement | null>;
  procVirtualLayout: VirtualRowLayout;
  visibleProcTableItems: ProcRowItem[];
  filteredProcessesCount: number;
  visibleExitedProcessesCount: number;
  hasActiveProcFilters: boolean;
  onClearProcFilters: () => void;
  selectedPid: number | null;
  selectedExitedProc: ProcessEntry | null;
  rovingProcRowKey: string | null;
  copiedPid: number | null;
  snapshotDiff: SnapshotDiffResult | null;
  identByPid: Map<number, ProcessIdentification>;
  tagsByPid: Map<number, ProcessTagRule[]>;
  registerProcRowRef: (rowKey: string, el: HTMLTableRowElement | null) => void;
  onFocusProcRow: (rowKey: string) => void;
  onSelectActiveProcess: (pid: number, forceJumpToPorts?: boolean) => void;
  onSelectExitedProcess: (proc: ProcessEntry) => void;
  onCopyCommand: (proc: ProcessEntry) => void;
  onRowKeyDown: (
    ev: React.KeyboardEvent<HTMLTableRowElement>,
    rowIdx: number,
    item: ProcRowItem
  ) => void;
}

export const ProcNetProcessPane: React.FC<ProcNetProcessPaneProps> = ({
  effectiveLayout,
  splitRatio,
  totalShownProcesses,
  onOpenTagSettings,
  offlineCachedMode,
  loadingMode,
  showSpinner,
  onRefreshProc,
  procSearchInputRef,
  procQuery,
  onProcQueryChange,
  procSortKey,
  procSortDir,
  onSetProcSortRisk,
  onToggleProcSort,
  anomalousCount,
  effectiveOnlyAnomalous,
  onToggleOnlyAnomalous,
  onlyWithPorts,
  onToggleOnlyWithPorts,
  tagHitCounts,
  activeSelectedTagId,
  onSelectTagId,
  procViewportCallbackRef,
  procTbodyRef,
  procVirtualLayout,
  visibleProcTableItems,
  filteredProcessesCount,
  visibleExitedProcessesCount,
  hasActiveProcFilters,
  onClearProcFilters,
  selectedPid,
  selectedExitedProc,
  rovingProcRowKey,
  copiedPid,
  snapshotDiff,
  identByPid,
  tagsByPid,
  registerProcRowRef,
  onFocusProcRow,
  onSelectActiveProcess,
  onSelectExitedProcess,
  onCopyCommand,
  onRowKeyDown,
}) => {
  const { t, locale } = useI18n();

  return (
    <section
      style={
        effectiveLayout === 'split'
          ? ({ '--procnet-split': `${splitRatio}%` } as React.CSSProperties)
          : undefined
      }
      className={cn(
        'flex min-h-[160px] min-w-0 flex-col overflow-hidden rounded-lg border border-border bg-card',
        effectiveLayout === 'split'
          ? 'flex-1 @[960px]:shrink-0 @[960px]:grow-0 @[960px]:basis-[var(--procnet-split)]'
          : 'flex-1'
      )}
      data-testid="procnet-proc-panel"
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon icon={CpuIcon} strokeWidth={2} className="size-4 text-muted-foreground" />
          <h2 className="font-heading text-xs font-semibold text-foreground">
            {t('procnet.panel_processes')}
          </h2>
          <Badge
            variant="secondary"
            className="font-mono text-2xs tabular-nums"
            data-testid="procnet-proc-count"
          >
            {totalShownProcesses}
          </Badge>
        </div>

        <div className="flex flex-wrap items-center gap-1">
          {onOpenTagSettings && (
            <TooltipLabel content={t('procnet.configure_tags_tooltip')}>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                className="shrink-0 whitespace-nowrap"
                onClick={onOpenTagSettings}
                data-testid="procnet-tag-settings-btn"
              >
                <HugeiconsIcon icon={Tag01Icon} strokeWidth={2} />
                <span>{t('procnet.tag_rules')}</span>
              </Button>
            </TooltipLabel>
          )}
          {!offlineCachedMode && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              className="shrink-0 whitespace-nowrap"
              disabled={loadingMode !== null}
              onClick={onRefreshProc}
              data-testid="procnet-refresh-proc-btn"
            >
              {showSpinner && loadingMode === 'proc' ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
              )}
              <span>{t('procnet.refresh_proc')}</span>
            </Button>
          )}
        </div>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-1">
        <div className="relative min-w-[160px] flex-1">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="size-4 pointer-events-none absolute top-1/2 left-2 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            ref={procSearchInputRef}
            size="sm"
            value={procQuery}
            onChange={(e) => onProcQueryChange(e.target.value)}
            placeholder={t('procnet.search_proc_placeholder')}
            aria-label={t('procnet.search_proc_placeholder')}
            className="pr-8 pl-8 text-xs"
            data-testid="procnet-proc-search"
          />
          {procQuery ? (
            <button
              type="button"
              aria-label={t('procnet.clear_search')}
              data-testid="procnet-proc-search-clear"
              onClick={() => onProcQueryChange('')}
              className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
            </button>
          ) : (
            <Kbd
              aria-hidden="true"
              className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2"
            >
              /
            </Kbd>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            size="xs"
            variant="ghost"
            aria-pressed={procSortKey === 'risk'}
            className={cn(
              'shrink-0 whitespace-nowrap',
              procSortKey === 'risk' &&
                'border border-status-info-border bg-status-info-subtle text-status-info-fg hover:bg-status-info-subtle'
            )}
            onClick={onSetProcSortRisk}
            data-testid="procnet-sort-risk-btn"
          >
            <HugeiconsIcon icon={Sorting05Icon} strokeWidth={2} />
            <span>{t('procnet.sort_risk')}</span>
          </Button>
          {anomalousCount > 0 && (
            <TooltipLabel content={t('procnet.only_anomalous_tooltip')}>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-pressed={effectiveOnlyAnomalous}
                onClick={onToggleOnlyAnomalous}
                data-testid="procnet-only-anomalous-btn"
                className={cn(
                  'shrink-0 whitespace-nowrap',
                  effectiveOnlyAnomalous &&
                    'border border-status-danger-border bg-status-danger-subtle text-status-danger-fg hover:bg-status-danger-subtle'
                )}
              >
                <HugeiconsIcon
                  icon={Alert02Icon}
                  strokeWidth={2}
                  className="text-status-danger-fg"
                />
                <span>{t('procnet.only_anomalous')}</span>
                <span className="font-mono text-2xs tabular-nums">{anomalousCount}</span>
                <Kbd className="h-4 min-w-4 px-1">A</Kbd>
              </Button>
            </TooltipLabel>
          )}
          <Button
            type="button"
            size="xs"
            variant="ghost"
            aria-pressed={onlyWithPorts}
            className={cn(
              'shrink-0 whitespace-nowrap',
              onlyWithPorts &&
                'border border-status-info-border bg-status-info-subtle text-status-info-fg hover:bg-status-info-subtle'
            )}
            onClick={onToggleOnlyWithPorts}
            data-testid="procnet-only-with-ports-btn"
          >
            <HugeiconsIcon icon={Link01Icon} strokeWidth={2} />
            <span>{t('procnet.only_with_ports')}</span>
          </Button>
        </div>
      </div>

      {tagHitCounts.length > 0 && (
        <div
          className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/10 px-3 py-1"
          data-testid="procnet-tag-filter-bar"
        >
          <HugeiconsIcon
            icon={Tag01Icon}
            size={12}
            strokeWidth={2}
            className="shrink-0 text-muted-foreground"
          />
          {tagHitCounts.map(({ rule, count }) => {
            const active = activeSelectedTagId === rule.id;
            const ruleLabel = formatProcessTagRuleLabel(rule, t);
            return (
              <TooltipLabel
                key={rule.id}
                content={t('procnet.tag_filter_tooltip', {
                  label: ruleLabel,
                  count,
                })}
              >
                <button
                  type="button"
                  data-testid={`procnet-tag-filter-${rule.id}`}
                  aria-pressed={active}
                  onClick={() => onSelectTagId(active ? null : rule.id)}
                  className={cn(
                    'inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-2xs leading-none font-medium whitespace-nowrap transition-colors',
                    processTagBadgeClass(rule.tone),
                    active
                      ? 'ring-2 ring-ring/50 ring-offset-1 ring-offset-card'
                      : 'hover:brightness-95 dark:hover:brightness-110'
                  )}
                >
                  <span
                    className={cn('size-2 shrink-0 rounded-full', processTagDotClass(rule.tone))}
                  />
                  <span>{ruleLabel}</span>
                  <span className="font-mono text-2xs tabular-nums">{count}</span>
                </button>
              </TooltipLabel>
            );
          })}
          {activeSelectedTagId && (
            <button
              type="button"
              onClick={() => onSelectTagId(null)}
              className="ml-auto shrink-0 cursor-pointer text-2xs whitespace-nowrap text-muted-foreground hover:text-foreground"
            >
              {t('procnet.clear_tag_filter')}
            </button>
          )}
        </div>
      )}

      <ScrollArea
        orientation="both"
        className="min-h-0 flex-1"
        viewportRef={procViewportCallbackRef}
        viewportClassName="pr-4 pb-4"
        viewportProps={{ 'data-testid': 'procnet-proc-scroll' }}
      >
        {filteredProcessesCount === 0 && visibleExitedProcessesCount === 0 ? (
          <EmptyState
            size="row"
            announce
            title={t('procnet.empty_procs')}
            actions={
              hasActiveProcFilters
                ? [
                    {
                      label: t('procnet.clear_filters'),
                      variant: 'ghost',
                      onClick: onClearProcFilters,
                    },
                  ]
                : undefined
            }
          />
        ) : (
          <Table
            role="grid"
            className="min-w-[480px] table-fixed"
            containerClassName="overflow-visible"
          >
            <colgroup>
              <col className="w-20" />
              <col />
              <col className="w-28" />
              <col className="w-24" />
            </colgroup>
            <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
              <TableRow>
                <TableHead
                  className="w-20"
                  aria-sort={
                    procSortKey === 'pid'
                      ? procSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onToggleProcSort('pid')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_pid')}</span>
                    {procSortKey === 'pid' && (
                      <HugeiconsIcon
                        icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  aria-sort={
                    procSortKey === 'name'
                      ? procSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onToggleProcSort('name')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_process')}</span>
                    {procSortKey === 'name' && (
                      <HugeiconsIcon
                        icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="w-28"
                  aria-sort={
                    procSortKey === 'user'
                      ? procSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onToggleProcSort('user')}
                    className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_user')}</span>
                    {procSortKey === 'user' && (
                      <HugeiconsIcon
                        icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
                <TableHead
                  className="w-24 text-right"
                  aria-sort={
                    procSortKey === 'ports'
                      ? procSortDir === 'asc'
                        ? 'ascending'
                        : 'descending'
                      : 'none'
                  }
                >
                  <button
                    type="button"
                    onClick={() => onToggleProcSort('ports')}
                    className="ml-auto inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                  >
                    <span>{t('procnet.col_ports_link')}</span>
                    {procSortKey === 'ports' && (
                      <HugeiconsIcon
                        icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                        strokeWidth={2}
                        className="size-3"
                      />
                    )}
                  </button>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody ref={procTbodyRef}>
              {procVirtualLayout.topSpacerHeight > 0 && (
                <tr aria-hidden="true" className="border-0">
                  <td
                    colSpan={4}
                    style={{ height: procVirtualLayout.topSpacerHeight, padding: 0 }}
                  />
                </tr>
              )}
              {visibleProcTableItems.map((item, offset) => {
                const rowIdx = procVirtualLayout.startIndex + offset;
                const { proc, rowKey } = item;
                const isSelected =
                  item.kind === 'active'
                    ? selectedPid === proc.pid
                    : selectedExitedProc?.pid === proc.pid &&
                      selectedExitedProc?.name === proc.name;
                return (
                  <ProcNetProcessRow
                    key={rowKey}
                    item={item}
                    rowIndex={rowIdx}
                    isSelected={isSelected}
                    isFocused={rovingProcRowKey === rowKey}
                    isCopied={copiedPid === proc.pid}
                    isAdded={
                      item.kind === 'active' &&
                      Boolean(snapshotDiff?.addedProcessPids.has(proc.pid))
                    }
                    ident={item.kind === 'active' ? identByPid.get(proc.pid) : undefined}
                    procTags={
                      item.kind === 'active'
                        ? (tagsByPid.get(proc.pid) ?? EMPTY_PROC_TAGS)
                        : EMPTY_PROC_TAGS
                    }
                    locale={locale}
                    t={t}
                    registerRowRef={registerProcRowRef}
                    onFocusRow={onFocusProcRow}
                    onSelectActive={onSelectActiveProcess}
                    onSelectExited={onSelectExitedProcess}
                    onCopyCommand={onCopyCommand}
                    onRowKeyDown={onRowKeyDown}
                  />
                );
              })}
              {procVirtualLayout.bottomSpacerHeight > 0 && (
                <tr aria-hidden="true" className="border-0">
                  <td
                    colSpan={4}
                    style={{ height: procVirtualLayout.bottomSpacerHeight, padding: 0 }}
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
