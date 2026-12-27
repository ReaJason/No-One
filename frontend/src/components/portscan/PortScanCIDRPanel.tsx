import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowLeft01Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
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
import type { I18nKey, TranslateFn } from '@/lib/i18n';
import {
  computeCIDRProgressPercent,
  isPortScanCIDRStatusActive,
  summarizePortScanCIDRReport,
  summarizePortScanCIDRTask,
  type PortScanCIDRSummary,
} from '@/lib/portscan/portScanCIDR';
import { formatLocalDateTime } from '@/lib/time';
import type {
  PortScanCIDRHostResult,
  PortScanCIDRReport,
  PortScanCIDRStatus,
  PortScanCIDRTask,
  PortScanHistoryEntry,
} from '@/types';
import { LazyRawJsonDetails } from './LazyRawJsonDetails';
import { PortScanResponseDetail } from './PortScanResponseDetail';

export const CIDR_TASK_STATUS_LABEL_KEY: Record<PortScanCIDRStatus, I18nKey> = {
  queued: 'portscan.cidr_status_queued',
  running: 'portscan.cidr_status_running',
  completed: 'portscan.cidr_status_completed',
  failed: 'portscan.cidr_status_failed',
  cancelled: 'portscan.cidr_status_cancelled',
  interrupted: 'portscan.cidr_status_interrupted',
};

function statusBadgeVariant(status: PortScanCIDRStatus): 'secondary' | 'destructive' | 'outline' {
  if (status === 'failed') return 'destructive';
  if (status === 'queued' || status === 'running') return 'secondary';
  return 'outline';
}

const MetricCard: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/20 p-2">
    <span className="text-2xs text-muted-foreground">{label}</span>
    <span className="min-w-0 break-all font-mono text-xs font-semibold tabular-nums text-foreground">
      {value}
    </span>
  </div>
);

const DetailRow: React.FC<{ label: string; value: string; tone?: 'destructive' }> = ({
  label,
  value,
  tone,
}) => (
  <div className="flex items-start justify-between gap-3 border-b border-border/50 py-1 text-2xs last:border-b-0">
    <span className="shrink-0 text-muted-foreground">{label}</span>
    <span
      className={cn(
        'min-w-0 break-all text-right font-mono text-foreground select-text',
        tone === 'destructive' && 'text-destructive'
      )}
    >
      {value}
    </span>
  </div>
);

interface PortScanCIDRHostRowProps {
  item: PortScanCIDRHostResult;
  isSelected: boolean;
  showEnhanced: boolean;
  onSelectHost: (host: string) => void;
  t: TranslateFn;
}

const PortScanCIDRHostRow = React.memo(function PortScanCIDRHostRow({
  item,
  isSelected,
  showEnhanced,
  onSelectHost,
  t,
}: PortScanCIDRHostRowProps) {
  const isOk = item.status === 'ok';
  return (
    <TableRow data-vrow-id={item.host} className={isSelected ? 'bg-muted/50' : undefined}>
      <TableCell className="truncate whitespace-nowrap font-mono text-xs">
        <button
          type="button"
          aria-pressed={isSelected}
          data-testid={`portscan-cidr-host-${item.host}`}
          onClick={() => onSelectHost(item.host)}
          className="rounded-sm font-mono text-xs font-medium text-primary outline-none hover:underline focus-visible:ring-1 focus-visible:ring-ring/50"
        >
          {item.host}
        </button>
      </TableCell>
      <TableCell className="whitespace-nowrap">
        <Badge variant={isOk ? 'secondary' : 'destructive'} className="text-2xs">
          {isOk ? t('portscan.cidr_host_status_ok') : t('portscan.cidr_host_status_error')}
        </Badge>
      </TableCell>
      <TableCell align="end" className="whitespace-nowrap font-mono tabular-nums">
        {item.open_count}
      </TableCell>
      <TableCell align="end" className="whitespace-nowrap font-mono tabular-nums">
        {item.checked_count}
      </TableCell>
      {showEnhanced && (
        <>
          <TableCell align="end" className="whitespace-nowrap font-mono tabular-nums">
            {item.banner_count ?? 0}
          </TableCell>
          <TableCell align="end" className="whitespace-nowrap font-mono tabular-nums">
            {item.fingerprint_count ?? 0}
          </TableCell>
          <TableCell align="end" className="whitespace-nowrap font-mono tabular-nums">
            {item.udp_probe_count ?? 0}
          </TableCell>
        </>
      )}
      <TableCell
        align="end"
        className="whitespace-nowrap font-mono tabular-nums text-muted-foreground"
      >
        {`${item.duration_ms} ms`}
      </TableCell>
    </TableRow>
  );
});

interface CIDRReportBodyProps {
  summary: PortScanCIDRSummary;
  results: readonly PortScanCIDRHostResult[];
  errorMessage?: string;
  rawReport?: PortScanCIDRReport;
  emptyHostsLabel?: string;
  t: TranslateFn;
}

export const CIDRReportBody: React.FC<CIDRReportBodyProps> = ({
  summary,
  results,
  errorMessage,
  rawReport,
  emptyHostsLabel,
  t,
}) => {
  const defaultHost = useMemo(() => {
    const withOpen = results.find((item) => item.status === 'ok' && item.open_count > 0);
    return (withOpen ?? results[0])?.host ?? '';
  }, [results]);
  const [selectedHost, setSelectedHost] = useState('');
  const effectiveHost = results.some((item) => item.host === selectedHost)
    ? selectedHost
    : defaultHost;
  const selectedResult = results.find((item) => item.host === effectiveHost) ?? null;
  const showEnhanced =
    summary.enhanced ||
    results.some(
      (item) =>
        Boolean(item.enhanced) ||
        (item.banner_count ?? 0) > 0 ||
        (item.fingerprint_count ?? 0) > 0 ||
        (item.udp_probe_count ?? 0) > 0
    );
  const checkedValue =
    summary.totalPorts !== undefined
      ? t('portscan.response_checked_ratio', {
          checked: summary.checkedPorts,
          total: summary.totalPorts,
        })
      : String(summary.checkedPorts);

  const {
    viewportCallbackRef: hostViewportRef,
    tbodyRef: hostTbodyRef,
    virtualLayout: hostVirtualLayout,
  } = useVirtualTableRows({
    items: results,
    getItemId: (item) => item.host,
    estimatedRowHeight: 38,
    overscan: 16,
    headerHeight: 40,
    defaultViewportHeight: 224,
    resetKey: summary.network,
  });

  const visibleHostResults = useMemo(
    () => results.slice(hostVirtualLayout.startIndex, hostVirtualLayout.endIndex),
    [hostVirtualLayout.endIndex, hostVirtualLayout.startIndex, results]
  );

  const hostColCount = showEnhanced ? 8 : 5;

  return (
    <div className="@container flex flex-col gap-3" data-testid="portscan-cidr-report">
      {errorMessage && (
        <Alert variant="destructive" className="rounded-md py-2">
          <AlertDescription className="text-xs">{errorMessage}</AlertDescription>
        </Alert>
      )}

      <div className="grid grid-cols-2 gap-2 @md:grid-cols-3 @3xl:grid-cols-5">
        <MetricCard label={t('portscan.cidr_metric_network')} value={summary.network} />
        <MetricCard
          label={t('portscan.cidr_metric_hosts')}
          value={t('portscan.response_checked_ratio', {
            checked: summary.completedHosts,
            total: summary.hostCount,
          })}
        />
        <MetricCard
          label={t('portscan.cidr_metric_failed_hosts')}
          value={String(summary.failedHosts)}
        />
        <MetricCard
          label={t('portscan.cidr_metric_open_hosts')}
          value={String(summary.openHostCount)}
        />
        <MetricCard
          label={t('portscan.cidr_metric_open_ports')}
          value={String(summary.openPortCount)}
        />
        <MetricCard label={t('portscan.cidr_metric_checked_ports')} value={checkedValue} />
        <MetricCard
          label={t('portscan.cidr_metric_duration')}
          value={t('portscan.response_duration_ms', { ms: summary.durationMs })}
        />
        {showEnhanced && (
          <>
            <MetricCard
              label={t('portscan.cidr_metric_banners')}
              value={String(summary.bannerCount)}
            />
            <MetricCard
              label={t('portscan.cidr_metric_fingerprints')}
              value={String(summary.fingerprintCount)}
            />
            <MetricCard
              label={t('portscan.cidr_metric_udp_probes')}
              value={String(summary.udpProbeCount)}
            />
            <MetricCard
              label={t('portscan.cidr_metric_udp_responded')}
              value={String(summary.udpRespondedCount)}
            />
          </>
        )}
      </div>

      <div className="flex flex-col gap-1">
        <span className="text-xs font-semibold text-foreground">
          {t('portscan.cidr_hosts_title', { count: results.length })}
        </span>
        {results.length === 0 ? (
          <span className="text-2xs text-muted-foreground">
            {emptyHostsLabel ?? t('portscan.cidr_no_hosts')}
          </span>
        ) : (
          <ScrollArea
            orientation="both"
            className="max-h-56 rounded-md border border-border"
            viewportRef={hostViewportRef}
            viewportClassName="pe-4 pb-4"
            viewportProps={{ 'data-testid': 'portscan-cidr-host-scroll' }}
          >
            <Table
              className={cn(showEnhanced ? 'min-w-[680px]' : 'min-w-[460px]', 'table-fixed')}
              containerClassName="overflow-visible"
            >
              <colgroup>
                <col />
                <col className="w-24" />
                <col className="w-20" />
                <col className="w-24" />
                {showEnhanced && (
                  <>
                    <col className="w-20" />
                    <col className="w-20" />
                    <col className="w-20" />
                  </>
                )}
                <col className="w-24" />
              </colgroup>
              <TableHeader className="sticky top-0 z-10 bg-card">
                <TableRow>
                  <TableHead>{t('portscan.cidr_col_host')}</TableHead>
                  <TableHead className="w-24">{t('portscan.cidr_col_status')}</TableHead>
                  <TableHead align="end" className="w-20">
                    {t('portscan.cidr_col_open')}
                  </TableHead>
                  <TableHead align="end" className="w-24">
                    {t('portscan.cidr_col_checked')}
                  </TableHead>
                  {showEnhanced && (
                    <>
                      <TableHead align="end" className="w-20">
                        {t('portscan.cidr_col_banners')}
                      </TableHead>
                      <TableHead align="end" className="w-20">
                        {t('portscan.cidr_col_fp')}
                      </TableHead>
                      <TableHead align="end" className="w-20">
                        {t('portscan.cidr_col_udp')}
                      </TableHead>
                    </>
                  )}
                  <TableHead align="end" className="w-24">
                    {t('portscan.cidr_col_duration')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody ref={hostTbodyRef}>
                {hostVirtualLayout.topSpacerHeight > 0 && (
                  <tr aria-hidden="true" className="border-0">
                    <td
                      colSpan={hostColCount}
                      style={{ height: hostVirtualLayout.topSpacerHeight, padding: 0 }}
                    />
                  </tr>
                )}
                {visibleHostResults.map((item) => (
                  <PortScanCIDRHostRow
                    key={item.host}
                    item={item}
                    isSelected={item.host === effectiveHost}
                    showEnhanced={showEnhanced}
                    onSelectHost={setSelectedHost}
                    t={t}
                  />
                ))}
                {hostVirtualLayout.bottomSpacerHeight > 0 && (
                  <tr aria-hidden="true" className="border-0">
                    <td
                      colSpan={hostColCount}
                      style={{ height: hostVirtualLayout.bottomSpacerHeight, padding: 0 }}
                    />
                  </tr>
                )}
              </TableBody>
            </Table>
          </ScrollArea>
        )}
      </div>

      {selectedResult && (
        <div
          className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-3"
          data-testid="portscan-cidr-host-detail"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-mono text-xs font-semibold text-foreground">
              {selectedResult.host}
            </span>
            <div className="flex flex-wrap items-center gap-2">
              {selectedResult.backend && (
                <Badge variant="outline" className="font-mono text-2xs">
                  {selectedResult.backend}
                </Badge>
              )}
              <Badge
                variant={selectedResult.status === 'ok' ? 'secondary' : 'destructive'}
                className="text-2xs"
              >
                {selectedResult.status === 'ok'
                  ? t('portscan.cidr_host_status_ok')
                  : t('portscan.cidr_host_status_error')}
              </Badge>
            </div>
          </div>
          <div className="flex flex-col">
            <DetailRow
              label={t('portscan.cidr_host_open_ports')}
              value={
                selectedResult.open_ports && selectedResult.open_ports.length > 0
                  ? selectedResult.open_ports.join(', ')
                  : t('common.none')
              }
            />
            <DetailRow
              label={t('portscan.cidr_host_checked')}
              value={String(selectedResult.checked_count)}
            />
            <DetailRow
              label={t('portscan.summary_duration')}
              value={`${selectedResult.duration_ms} ms`}
            />
            {showEnhanced && (
              <DetailRow
                label={t('portscan.cidr_host_enhanced_counts')}
                value={t('portscan.cidr_host_enhanced_counts_value', {
                  banners: selectedResult.banner_count ?? 0,
                  fingerprints: selectedResult.fingerprint_count ?? 0,
                  udp: selectedResult.udp_probe_count ?? 0,
                  responded: selectedResult.udp_responded_count ?? 0,
                })}
              />
            )}
            {selectedResult.error_code && (
              <DetailRow
                label={t('portscan.cidr_host_error_code')}
                value={selectedResult.error_code}
                tone="destructive"
              />
            )}
            {selectedResult.error_message && (
              <DetailRow
                label={t('portscan.cidr_host_error_message')}
                value={selectedResult.error_message}
                tone="destructive"
              />
            )}
          </div>
          {selectedResult.response ? (
            <PortScanResponseDetail response={selectedResult.response} t={t} />
          ) : (
            <span className="text-2xs text-muted-foreground">
              {t('portscan.cidr_host_no_response')}
            </span>
          )}
        </div>
      )}

      {rawReport && (
        <LazyRawJsonDetails
          data={rawReport}
          label={t('portscan.raw_json')}
          testId="portscan-cidr-raw"
        />
      )}
    </div>
  );
};

interface PortScanCIDRPanelProps {
  tasks: readonly PortScanCIDRTask[];
  selectedTaskId: string;
  loading: boolean;
  cancellingTaskId: string | null;
  historyReport: { report: PortScanCIDRReport; entry: PortScanHistoryEntry } | null;
  onSelectTask: (taskId: string) => void;
  onCancelTask: (taskId: string) => void;
  onClearHistoryReport: () => void;
  offline: boolean;
  t: TranslateFn;
}

export const PortScanCIDRPanel: React.FC<PortScanCIDRPanelProps> = ({
  tasks,
  selectedTaskId,
  loading,
  cancellingTaskId,
  historyReport,
  onSelectTask,
  onCancelTask,
  onClearHistoryReport,
  offline,
  t,
}) => {
  const selectedTask = tasks.find((item) => item.id === selectedTaskId) ?? tasks[0] ?? null;

  if (historyReport) {
    return (
      <div
        className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden rounded-2xl border border-border bg-card p-3"
        data-testid="portscan-cidr-panel"
      >
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={onClearHistoryReport}
              data-testid="portscan-cidr-back-btn"
            >
              <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} />
              <span>{t('portscan.cidr_back_to_tasks')}</span>
            </Button>
            <span className="text-xs font-semibold text-foreground">
              {t('portscan.cidr_history_report_title')}
            </span>
            <Badge variant="outline" className="text-2xs">
              {t('portscan.cidr_history_badge')}
            </Badge>
          </div>
          <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
            <span>{historyReport.report.cidr}</span>
            <span>{formatLocalDateTime(historyReport.entry.created_at)}</span>
          </div>
        </div>
        <ScrollArea
          className="min-h-0 flex-1"
          viewportClassName="flex flex-col gap-2 pe-4 pb-3"
          viewportProps={{ 'data-testid': 'portscan-cidr-history-scroll' }}
        >
          <CIDRReportBody
            summary={summarizePortScanCIDRReport(historyReport.report)}
            results={historyReport.report.results ?? []}
            errorMessage={historyReport.entry.error_message || undefined}
            rawReport={historyReport.report}
            t={t}
          />
        </ScrollArea>
      </div>
    );
  }

  const summary = selectedTask ? summarizePortScanCIDRTask(selectedTask) : null;
  const isActive = selectedTask ? isPortScanCIDRStatusActive(selectedTask.status) : false;
  const percent = selectedTask
    ? computeCIDRProgressPercent(selectedTask.completed_hosts, selectedTask.host_count)
    : 0;
  const isCancelling = selectedTask !== null && cancellingTaskId === selectedTask.id;

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden rounded-2xl border border-border bg-card p-3"
      data-testid="portscan-cidr-panel"
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="text-xs font-semibold text-foreground">
            {t('portscan.cidr_panel_title')}
          </span>
          {selectedTask && (
            <Badge
              variant={statusBadgeVariant(selectedTask.status)}
              className="text-2xs"
              data-testid="portscan-cidr-task-status"
            >
              {t(CIDR_TASK_STATUS_LABEL_KEY[selectedTask.status])}
            </Badge>
          )}
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2">
          <NativeSelect
            size="sm"
            className="w-full max-w-[360px]"
            aria-label={t('portscan.cidr_task_select_aria')}
            data-testid="portscan-cidr-task-select"
            value={selectedTask?.id ?? ''}
            disabled={tasks.length === 0}
            onChange={(e) => onSelectTask(e.target.value)}
          >
            {!selectedTask && (
              <NativeSelectOption value="">
                {t('portscan.cidr_task_select_placeholder')}
              </NativeSelectOption>
            )}
            {tasks.map((task) => (
              <NativeSelectOption key={task.id} value={task.id}>
                {t('portscan.cidr_task_option', {
                  time: formatLocalDateTime(task.created_at),
                  cidr: task.cidr,
                  status: t(CIDR_TASK_STATUS_LABEL_KEY[task.status]),
                })}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          {selectedTask && isActive && !offline && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={isCancelling}
              onClick={() => onCancelTask(selectedTask.id)}
              data-testid="portscan-cidr-cancel-btn"
            >
              {isCancelling ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
              )}
              <span>
                {isCancelling ? t('portscan.cidr_cancelling') : t('portscan.cidr_cancel_task')}
              </span>
            </Button>
          )}
        </div>
      </div>

      {loading && tasks.length === 0 ? (
        <div className="flex min-h-0 flex-1 items-center justify-center">
          <Spinner className="size-5" />
        </div>
      ) : !selectedTask || !summary ? (
        <div className="flex min-h-0 flex-1 items-center justify-center p-3">
          <EmptyState
            size="card"
            data-testid="portscan-cidr-empty"
            title={t('portscan.cidr_tasks_empty_title')}
            description={t('portscan.cidr_tasks_empty_desc')}
          />
        </div>
      ) : (
        <>
          <div className="flex shrink-0 flex-col gap-1" data-testid="portscan-cidr-progress">
            <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
              <span className="font-mono tabular-nums">
                {t('portscan.cidr_progress_hosts', {
                  completed: selectedTask.completed_hosts,
                  total: selectedTask.host_count,
                })}
              </span>
              <span className="font-mono tabular-nums text-foreground">{`${percent}%`}</span>
            </div>
            <div
              role="progressbar"
              aria-label={t('portscan.cidr_progress_aria')}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={percent}
              className="h-2 w-full overflow-hidden rounded-full bg-muted"
            >
              <div
                className="h-full rounded-full bg-primary transition-[width]"
                style={{ width: `${percent}%` }}
              />
            </div>
          </div>
          <ScrollArea
            className="min-h-0 flex-1"
            viewportClassName="flex flex-col gap-2 pe-4 pb-3"
            viewportProps={{ 'data-testid': 'portscan-cidr-scroll' }}
          >
            <CIDRReportBody
              summary={summary}
              results={selectedTask.results ?? []}
              errorMessage={selectedTask.error_message || undefined}
              emptyHostsLabel={
                isActive ? t('portscan.cidr_waiting_hosts') : t('portscan.cidr_no_hosts')
              }
              t={t}
            />
          </ScrollArea>
        </>
      )}
    </div>
  );
};
