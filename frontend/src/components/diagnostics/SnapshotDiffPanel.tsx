import React, { memo, useMemo, useState } from 'react';
import { cn } from 'cn';

import {
  DIFF_EXCLUDED_META_KEYS,
  formatTimestamp,
  type SnapshotDiffRow,
} from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import type { AppError } from '@/api';
import { useI18n } from '@/lib/i18n';
import type { Snapshot } from '@/types';

type DiffFilter = 'all' | 'config' | 'volatile';

interface SnapshotDiffPanelProps {
  snapshots: Snapshot[];
  activeSnap: Snapshot;
  compareBaseRunId: string;
  onChangeBaseRunId: (runId: string) => void;
  compareBaseError: AppError | null;
  compareBaseLoading: boolean;
  compareBaseLoaded: boolean;
  hasBaseBody: boolean;
  onRetryBase: () => void;
  diffRows: SnapshotDiffRow[];
}

function renderDiffKindMeta(
  kind: SnapshotDiffRow['kind'],
  t: (
    key: 'diag.diff_badge_added' | 'diag.diff_badge_removed' | 'diag.diff_badge_changed'
  ) => string
): { badgeClass: string; badgeLabel: string; afterClass: string } {
  if (kind === 'added') {
    return {
      badgeClass: 'text-status-ok',
      badgeLabel: t('diag.diff_badge_added'),
      afterClass: 'font-medium text-status-ok',
    };
  }
  if (kind === 'removed') {
    return {
      badgeClass: 'text-destructive',
      badgeLabel: t('diag.diff_badge_removed'),
      afterClass: 'text-muted-foreground',
    };
  }
  return {
    badgeClass: 'text-muted-foreground',
    badgeLabel: t('diag.diff_badge_changed'),
    afterClass: 'font-medium text-foreground',
  };
}

export const SnapshotDiffPanel = memo(function SnapshotDiffPanel({
  snapshots,
  activeSnap,
  compareBaseRunId,
  onChangeBaseRunId,
  compareBaseError,
  compareBaseLoading,
  compareBaseLoaded,
  hasBaseBody,
  onRetryBase,
  diffRows,
}: SnapshotDiffPanelProps) {
  const { t } = useI18n();
  const [filter, setFilter] = useState<DiffFilter>('all');

  const counts = useMemo(() => {
    let config = 0;
    let volatile = 0;
    for (const r of diffRows) {
      if (r.category === 'volatile') volatile += 1;
      else config += 1;
    }
    return { all: diffRows.length, config, volatile };
  }, [diffRows]);

  const visibleRows = useMemo(() => {
    if (filter === 'all') return diffRows;
    return diffRows.filter((r) => r.category === filter);
  }, [diffRows, filter]);

  const changeCountLabel =
    visibleRows.length === 1
      ? t('diag.diff_change_single')
      : t('diag.diff_changes', { count: visibleRows.length });

  const baselineOptions = useMemo(
    () =>
      snapshots
        .map((sn, idx) => ({ sn, seq: snapshots.length - idx }))
        .filter(({ sn }) => sn.run_id !== activeSnap.run_id),
    [snapshots, activeSnap.run_id]
  );

  return (
    <section
      className="flex flex-col gap-3 border-t border-border/60 pt-6"
      data-testid="diag-diff-panel"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('diag.diff_title')}</ZhHeadingText>
          </h2>
          <label htmlFor="diag-baseline-select" className="text-xs text-muted-foreground">
            {t('diag.diff_col_baseline')}
          </label>
          <NativeSelect
            id="diag-baseline-select"
            size="sm"
            className="w-72 max-w-full font-mono"
            value={compareBaseRunId}
            onChange={(e) => onChangeBaseRunId(e.target.value)}
            aria-label={t('diag.baseline_snapshot_aria')}
          >
            {baselineOptions.map(({ sn, seq }) => (
              <NativeSelectOption key={sn.run_id} value={sn.run_id}>
                #{seq} · {formatTimestamp(sn.received_at)} ({sn.run_id})
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <span className="font-mono text-xs text-muted-foreground">→ {activeSnap.run_id}</span>
        </div>

        <span className="font-mono text-xs tabular-nums text-muted-foreground">
          {changeCountLabel}
        </span>
      </div>

      {diffRows.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <SegmentedControl
            size="sm"
            aria-label={t('diag.diff_title')}
            value={filter}
            onValueChange={(next) => setFilter(next)}
          >
            <SegmentedControlItem value="all">
              {t('diag.diff_filter_all', { count: counts.all })}
            </SegmentedControlItem>
            <SegmentedControlItem value="config">
              {t('diag.diff_filter_config', { count: counts.config })}
            </SegmentedControlItem>
            <SegmentedControlItem value="volatile">
              {t('diag.diff_filter_volatile', { count: counts.volatile })}
            </SegmentedControlItem>
          </SegmentedControl>
          <span className="text-xs text-muted-foreground">
            {t('diag.diff_excluded_hint', { keys: DIFF_EXCLUDED_META_KEYS.join(', ') })}
          </span>
        </div>
      )}

      {(() => {
        if (compareBaseError) {
          return (
            <FailedState
              size="row"
              error={compareBaseError}
              title={t('empty.diag_baseline_failed')}
              onRetry={onRetryBase}
              retrying={compareBaseLoading}
            />
          );
        }
        if (compareBaseLoading || !compareBaseLoaded) {
          return <div className="py-4 text-xs text-muted-foreground">{t('diag.diff_loading')}</div>;
        }
        if (!hasBaseBody) {
          return <EmptyState size="row" title={t('empty.diag_unreadable')} />;
        }
        if (visibleRows.length === 0) {
          if (diffRows.length === 0) {
            return <EmptyState size="row" title={t('diag.diff_none')} />;
          }
          return (
            <EmptyState
              size="row"
              title={t('diag.diff_category_empty')}
              actions={[
                {
                  label: t('diag.diff_show_all_changes'),
                  onClick: () => setFilter('all'),
                  variant: 'secondary',
                },
              ]}
            />
          );
        }
        return (
          <ScrollArea orientation="both" className="max-h-72" viewportClassName="pe-4 pb-4">
            <Table containerClassName="overflow-visible" className="table-fixed">
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="w-[30%] ps-3">{t('diag.diff_col_field')}</TableHead>
                  <TableHead align="end" className="w-[35%]">
                    {t('diag.diff_col_baseline')}
                  </TableHead>
                  <TableHead align="end" className="w-[35%] pe-3">
                    {t('diag.diff_col_current')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {visibleRows.map((row) => {
                  const meta = renderDiffKindMeta(row.kind, t);
                  return (
                    <TableRow key={row.key}>
                      <TableCell className="ps-3 align-top font-mono text-xs font-medium whitespace-normal wrap-anywhere text-foreground">
                        <div className="flex flex-wrap items-center gap-2">
                          <span>{row.key}</span>
                          <span className={cn('font-sans text-2xs font-medium', meta.badgeClass)}>
                            {meta.badgeLabel}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell
                        align="end"
                        className={cn(
                          'align-top font-mono text-xs whitespace-normal wrap-anywhere select-text',
                          row.kind === 'removed' ? 'text-destructive' : 'text-muted-foreground'
                        )}
                      >
                        {row.before ?? t('diag.diff_val_none')}
                      </TableCell>
                      <TableCell
                        align="end"
                        className={cn(
                          'pe-3 align-top font-mono text-xs whitespace-normal wrap-anywhere select-text',
                          meta.afterClass
                        )}
                      >
                        {row.after ?? t('diag.diff_val_removed')}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </ScrollArea>
        );
      })()}
    </section>
  );
});
