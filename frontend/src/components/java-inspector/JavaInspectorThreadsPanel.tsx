import React, { useMemo } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CheckmarkCircle02Icon,
  RefreshIcon,
  ShieldAlertIcon,
  SparklesIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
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
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { useI18n } from '@/lib/i18n';
import {
  THREAD_STATE_PILLS,
  countThreadStates,
  filterThreads,
  type ThreadStatePill,
} from '@/lib/java/javaInspectorHelpers';
import type {
  JavaInspectorDeadlockData,
  JavaInspectorThreadItem,
  JavaInspectorThreadStackData,
  JavaInspectorThreadsListData,
} from '@/types';

import { asArray, asRecord, asStr } from './shared';

function stateBadgeVariant(state: string): 'success' | 'destructive' | 'warning' | 'outline' {
  const s = (state || '').trim().toUpperCase();
  if (s === 'RUNNABLE') return 'success';
  if (s === 'BLOCKED') return 'destructive';
  if (s === 'WAITING' || s === 'TIMED_WAITING') return 'warning';
  return 'outline';
}

interface Props {
  siteId: string;
  liveDisabled: boolean;
  threadsLoading: boolean;
  deadlockLoading: boolean;
  threadsData: JavaInspectorThreadsListData | null;
  selectedStatePill: ThreadStatePill;
  onSelectStatePill: (pill: ThreadStatePill) => void;
  filterQuery: string;
  onChangeFilterQuery: (val: string) => void;
  thDaemonFilter: string;
  onChangeDaemonFilter: (val: string) => void;
  thSort: string;
  onChangeSort: (val: string) => void;
  thPage: number;
  onRefreshThreads: (pageOverride?: number) => void;
  onCheckDeadlocks: () => void;
  onDismissDeadlock: () => void;

  selectedThreadId: number | null;
  threadStackData: JavaInspectorThreadStackData | null;
  deadlockData: JavaInspectorDeadlockData | null;
  onSelectThread: (thread: JavaInspectorThreadItem) => void;
  onSelectThreadById: (threadId: number) => void;
  onRequestInterrupt: (thread: JavaInspectorThreadItem) => void;
  onInspectClassFromFrame: (className: string, loaderId?: string) => void;
  onInspectLoaderFromThread: (loaderId: string) => void;
}

export const JavaInspectorThreadsPanel: React.FC<Props> = ({
  siteId,
  liveDisabled,
  threadsLoading,
  deadlockLoading,
  threadsData,
  selectedStatePill,
  onSelectStatePill,
  filterQuery,
  onChangeFilterQuery,
  thDaemonFilter,
  onChangeDaemonFilter,
  thSort,
  onChangeSort,
  thPage,
  onRefreshThreads,
  onCheckDeadlocks,
  onDismissDeadlock,
  selectedThreadId,
  threadStackData,
  deadlockData,
  onSelectThread,
  onSelectThreadById,
  onRequestInterrupt,
  onInspectClassFromFrame,
  onInspectLoaderFromThread,
}) => {
  const { t } = useI18n();

  const allThreads = useMemo(
    () => asArray<JavaInspectorThreadItem>(asRecord(threadsData).threads ?? threadsData?.items),
    [threadsData]
  );

  const stateCounts = useMemo(() => countThreadStates(allThreads), [allThreads]);

  const visibleThreads = useMemo(
    () => filterThreads(allThreads, selectedStatePill, filterQuery),
    [allThreads, filterQuery, selectedStatePill]
  );

  const threadFilteredTotal = Number(
    asRecord(threadsData).filtered_total ?? threadsData?.total ?? allThreads.length
  );
  const threadPageSize = Number(asRecord(threadsData).page_size ?? 200) || 200;
  const threadTotalPages = Math.max(1, Math.ceil(threadFilteredTotal / threadPageSize));

  const threadVirtual = useVirtualTableRows({
    items: visibleThreads,
    getItemId: (item, idx) => `${item.id}:${idx}`,
    estimatedRowHeight: 36,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 360,
    resetKey: `${siteId}:threads:${visibleThreads.length}:${selectedStatePill}:${thPage}`,
  });

  const selectedThread = useMemo(
    () => allThreads.find((x) => x.id === selectedThreadId) ?? null,
    [allThreads, selectedThreadId]
  );

  const deadlockedCount = Number(
    asRecord(deadlockData).deadlocked_count ??
      deadlockData?.deadlocked_ids?.length ??
      deadlockData?.threads?.length ??
      0
  );
  const deadlockCycles = useMemo(() => {
    const raw = deadlockData?.cycles;
    return Array.isArray(raw) ? raw : [];
  }, [deadlockData]);

  const stackObj = useMemo(
    () => asRecord(threadStackData?.thread ?? threadStackData),
    [threadStackData]
  );
  const lockName = typeof stackObj.lock_name === 'string' ? stackObj.lock_name : '';
  const lockOwnerId = typeof stackObj.lock_owner_id === 'number' ? stackObj.lock_owner_id : -1;

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="ji-panel-threads"
    >
      {/* Top toolbar: clickable state count pills + filters + deadlock button */}
      <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1" data-testid="ji-threads-state-pills">
            {THREAD_STATE_PILLS.map((pill) => {
              const active = selectedStatePill === pill;
              const count = stateCounts[pill];
              return (
                <Button
                  key={pill}
                  type="button"
                  size="xs"
                  variant={active ? 'secondary' : 'outline'}
                  data-testid={`ji-threads-state-pill-${pill}`}
                  onClick={() => onSelectStatePill(pill)}
                >
                  <span className="font-mono text-3xs">{pill}</span>
                  <Badge
                    variant={
                      pill === 'BLOCKED' && count > 0
                        ? 'destructive'
                        : pill === 'RUNNABLE'
                          ? 'success'
                          : 'secondary'
                    }
                    className="font-mono text-3xs"
                  >
                    <span>{count}</span>
                  </Badge>
                </Button>
              );
            })}
          </div>

          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="ji-threads-deadlock-btn"
              disabled={liveDisabled || deadlockLoading}
              onClick={onCheckDeadlocks}
            >
              {deadlockLoading ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={SparklesIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{t('ji.threads_action_deadlock')}</span>
            </Button>
            <Button
              type="button"
              size="sm"
              data-testid="ji-threads-run-btn"
              disabled={liveDisabled || threadsLoading}
              onClick={() => onRefreshThreads(1)}
            >
              {threadsLoading ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{t('ji.threads_action_list')}</span>
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Input
            size="sm"
            className="min-w-48 flex-1"
            data-testid="ji-threads-filter-input"
            value={filterQuery}
            onChange={(e) => onChangeFilterQuery(e.target.value)}
            aria-label={t('ji.threads_name_placeholder')}
            placeholder={t('ji.threads_name_placeholder')}
          />
          <NativeSelect
            size="sm"
            className="w-32"
            disabled={liveDisabled}
            value={thDaemonFilter}
            aria-label={t('ji.threads_daemon_filter')}
            onChange={(e) => onChangeDaemonFilter(e.target.value)}
          >
            <NativeSelectOption value="">{t('ji.threads_daemon_all')}</NativeSelectOption>
            <NativeSelectOption value="1">{t('ji.threads_daemon_true')}</NativeSelectOption>
            <NativeSelectOption value="0">{t('ji.threads_daemon_false')}</NativeSelectOption>
          </NativeSelect>
          <NativeSelect
            size="sm"
            className="w-28"
            disabled={liveDisabled}
            value={thSort}
            aria-label={t('ji.threads_sort')}
            onChange={(e) => onChangeSort(e.target.value)}
          >
            <NativeSelectOption value="id">{t('ji.threads_sort_id')}</NativeSelectOption>
            <NativeSelectOption value="name">{t('ji.threads_sort_name')}</NativeSelectOption>
            <NativeSelectOption value="cpu_time">{t('ji.threads_sort_cpu')}</NativeSelectOption>
          </NativeSelect>

          {threadTotalPages > 1 && (
            <div className="flex items-center gap-2 font-mono text-2xs text-muted-foreground">
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={liveDisabled || thPage <= 1}
                onClick={() => onRefreshThreads(thPage - 1)}
              >
                {t('ji.threads_page_prev')}
              </Button>
              <span>
                {thPage} / {threadTotalPages}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={liveDisabled || thPage >= threadTotalPages}
                onClick={() => onRefreshThreads(thPage + 1)}
              >
                {t('ji.threads_page_next')}
              </Button>
            </div>
          )}
        </div>
      </div>

      {/* Deadlock alert banner */}
      {deadlockData && deadlockedCount > 0 && (
        <Alert variant="destructive" data-testid="ji-deadlock-banner">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertTitle className="flex items-center justify-between gap-2 text-xs">
            <span>{t('ji.threads_deadlock_banner_title', { count: deadlockedCount })}</span>
            <Button type="button" size="xs" variant="ghost" onClick={onDismissDeadlock}>
              <span>{t('ji.threads_dismiss')}</span>
            </Button>
          </AlertTitle>
          <AlertDescription className="flex flex-col gap-1 text-2xs">
            {deadlockCycles.length > 0 ? (
              deadlockCycles.map((cycle, idx) => (
                <div key={idx} className="flex flex-wrap items-center gap-1 font-mono">
                  <span className="font-sans font-medium">
                    {t('ji.threads_deadlock_cycle', { index: idx + 1 })}
                  </span>
                  {cycle.map((tid, i) => (
                    <React.Fragment key={`${tid}:${i}`}>
                      {i > 0 && <span>→</span>}
                      <button
                        type="button"
                        className="underline underline-offset-2 hover:opacity-80"
                        onClick={() => onSelectThreadById(tid)}
                      >
                        #{tid}
                      </button>
                    </React.Fragment>
                  ))}
                  {cycle.length > 1 && <span>→ #{cycle[0]}</span>}
                </div>
              ))
            ) : (
              <pre className="font-mono text-3xs whitespace-pre-wrap break-all">
                {JSON.stringify(deadlockData, null, 2)}
              </pre>
            )}
          </AlertDescription>
        </Alert>
      )}

      {deadlockData && deadlockedCount === 0 && (
        <Alert data-testid="ji-deadlock-ok-banner">
          <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} />
          <AlertDescription className="flex items-center justify-between gap-2 text-xs">
            <span>{t('ji.threads_deadlocks_none')}</span>
            <Button type="button" size="xs" variant="ghost" onClick={onDismissDeadlock}>
              <span>{t('ji.threads_dismiss')}</span>
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {/* Main split: Virtualized Threads Table + Right Stack Trace Panel */}
      <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
        <ScrollArea
          orientation="both"
          className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
          viewportRef={threadVirtual.viewportCallbackRef}
          viewportClassName="pe-4 pb-4"
        >
          <Table containerClassName="overflow-visible" className="min-w-[640px]">
            <TableHeader>
              <TableRow>
                <TableHead className="w-16">{t('ji.threads_col_id')}</TableHead>
                <TableHead>{t('ji.threads_col_name')}</TableHead>
                <TableHead className="w-32">{t('ji.threads_col_state')}</TableHead>
                <TableHead className="w-28">{t('ji.threads_col_group')}</TableHead>
                <TableHead className="w-24">{t('ji.threads_col_flags')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody ref={threadVirtual.tbodyRef}>
              {threadVirtual.virtualLayout.topSpacerHeight > 0 && (
                <TableRow aria-hidden="true">
                  <TableCell
                    colSpan={5}
                    style={{ height: threadVirtual.virtualLayout.topSpacerHeight, padding: 0 }}
                  />
                </TableRow>
              )}
              {visibleThreads
                .slice(threadVirtual.virtualLayout.startIndex, threadVirtual.virtualLayout.endIndex)
                .map((th) => (
                  <TableRow
                    key={th.id}
                    data-testid="ji-thread-row"
                    className={cn('cursor-pointer', selectedThreadId === th.id && 'bg-muted/70')}
                    onClick={() => onSelectThread(th)}
                  >
                    <TableCell className="font-mono text-xs">{th.id}</TableCell>
                    <TableCell className="font-mono text-xs break-all">{th.name}</TableCell>
                    <TableCell>
                      <Badge variant={stateBadgeVariant(th.state)} className="text-3xs">
                        <span>{th.state}</span>
                      </Badge>
                    </TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">
                      {th.group || '-'}
                    </TableCell>
                    <TableCell>
                      {th.protected && (
                        <Badge variant="secondary" className="text-3xs">
                          <HugeiconsIcon icon={ShieldAlertIcon} strokeWidth={2} />
                          <span>{t('ji.threads_protected')}</span>
                        </Badge>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              {threadVirtual.virtualLayout.bottomSpacerHeight > 0 && (
                <TableRow aria-hidden="true">
                  <TableCell
                    colSpan={5}
                    style={{ height: threadVirtual.virtualLayout.bottomSpacerHeight, padding: 0 }}
                  />
                </TableRow>
              )}
            </TableBody>
          </Table>
        </ScrollArea>

        <div
          className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
          data-testid="ji-thread-detail"
        >
          {selectedThread ? (
            <>
              <div className="flex items-start justify-between gap-2">
                <div className="flex min-w-0 flex-col gap-1">
                  <div className="font-mono text-xs font-semibold break-all text-foreground">
                    #{selectedThread.id} {selectedThread.name}
                  </div>
                  <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                    <Badge variant={stateBadgeVariant(selectedThread.state)} className="text-3xs">
                      <span>{selectedThread.state}</span>
                    </Badge>
                    {selectedThread.tccl_loader_id ? (
                      <button
                        type="button"
                        className="text-primary underline-offset-2 hover:underline break-all text-left"
                        onClick={() => onInspectLoaderFromThread(selectedThread.tccl_loader_id!)}
                      >
                        {selectedThread.tccl_loader_id}
                      </button>
                    ) : (
                      <span>-</span>
                    )}
                  </div>
                </div>
                <Button
                  type="button"
                  size="xs"
                  variant="destructive"
                  data-testid="ji-thread-interrupt-btn"
                  disabled={liveDisabled || Boolean(selectedThread.protected)}
                  title={selectedThread.protected_reason || undefined}
                  onClick={() => onRequestInterrupt(selectedThread)}
                >
                  <span>{t('ji.threads_interrupt')}</span>
                </Button>
              </div>

              {selectedThread.protected && selectedThread.protected_reason && (
                <p className="rounded-md bg-muted/40 p-2 text-2xs text-muted-foreground">
                  {selectedThread.protected_reason}
                </p>
              )}

              {lockName && (
                <div className="rounded-md border border-status-warn-border bg-status-warn-subtle p-2 font-mono text-2xs text-status-warn-fg break-all">
                  <span>{t('ji.threads_lock_owner', { lock: lockName, owner: lockOwnerId })}</span>
                  {lockOwnerId > 0 && (
                    <button
                      type="button"
                      className="ms-2 underline underline-offset-2"
                      onClick={() => onSelectThreadById(lockOwnerId)}
                    >
                      #{lockOwnerId}
                    </button>
                  )}
                </div>
              )}

              <div className="text-2xs font-semibold text-foreground">{t('ji.threads_frames')}</div>

              <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                <div className="flex flex-col gap-1 font-mono text-2xs">
                  {asArray(stackObj.frames).map((f, idx) => {
                    const fr = asRecord(f);
                    const className = asStr(fr.class_name, '');
                    const methodName = asStr(fr.method_name, '');
                    const fileName = asStr(fr.file_name, 'Unknown');
                    const lineNumber = asStr(fr.line_number, '-1');
                    return (
                      <div key={idx} className="break-all text-foreground">
                        {className ? (
                          <button
                            type="button"
                            data-testid="ji-thread-frame-class-link"
                            title={t('ji.threads_inspect_class_hint')}
                            className="font-mono text-primary underline-offset-2 hover:underline text-left"
                            onClick={() =>
                              onInspectClassFromFrame(className, selectedThread.tccl_loader_id)
                            }
                          >
                            {className}
                          </button>
                        ) : (
                          <span>?</span>
                        )}
                        <span>
                          .{methodName}({fileName}:{lineNumber})
                        </span>
                      </div>
                    );
                  })}
                </div>
              </ScrollArea>
            </>
          ) : (
            <p className="text-xs text-muted-foreground">{t('ji.threads_stack_empty')}</p>
          )}
        </div>
      </div>
    </div>
  );
};
