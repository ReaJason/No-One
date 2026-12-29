import React, { useCallback, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  Copy01Icon,
  Globe02Icon,
  NetworkIcon,
  Search01Icon,
  ShieldCheckIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { copyText } from '@/lib/clipboard';
import type { TranslateFn } from '@/lib/i18n';
import {
  buildHttpUrlForPort,
  formatHostPort,
  formatPresetDisplayName,
} from '@/lib/portscan/portScanPresets';
import type { PortScanFinding, PortScanResponse, RiskPortLevel, RiskPortPreset } from '@/types';
import { PortScanEnhancedSections } from './PortScanEnhancedSections';
import { CATEGORY_LABEL_KEY, RISK_SORT_WEIGHT, RiskLevelBadge, RiskLevelIcon } from './portScanUi';

type SortKey = 'risk' | 'port';
type SortDir = 'asc' | 'desc';

interface Props {
  result: PortScanResponse;
  formTargetIp: string;
  scanning: boolean;
  scanTargetIp: string;
  scanPortCount: number;
  scanElapsedSec: string;
  staleDueToError: boolean;
  localTargetSet: ReadonlySet<string>;
  presetById: ReadonlyMap<string, RiskPortPreset>;
  onCancelScan: () => void;
  onInspectPortInProcNet?: (port: number) => void;
  onOpenPortInHttpRepeater?: (url: string) => void;
  t: TranslateFn;
}

function resolveCategoryLabel(
  category: string,
  presetById: ReadonlyMap<string, RiskPortPreset>,
  t: TranslateFn
): string {
  const key = CATEGORY_LABEL_KEY[category];
  if (key) return t(key);
  const preset = presetById.get(category);
  if (preset) return formatPresetDisplayName(preset, t);
  return t('portscan.cat_custom');
}

export const WELL_KNOWN_PORT_SERVICES: Readonly<Record<number, string>> = {
  21: 'FTP',
  22: 'SSH',
  23: 'Telnet',
  25: 'SMTP',
  53: 'DNS',
  69: 'TFTP',
  80: 'HTTP',
  110: 'POP3',
  111: 'RPCBind',
  123: 'NTP',
  135: 'MSRPC',
  137: 'NetBIOS-NS',
  139: 'NetBIOS-SSN',
  143: 'IMAP',
  161: 'SNMP',
  389: 'LDAP',
  443: 'HTTPS',
  445: 'SMB',
  465: 'SMTPS',
  514: 'Syslog',
  587: 'SMTP-Submission',
  636: 'LDAPS',
  993: 'IMAPS',
  995: 'POP3S',
  1433: 'MSSQL',
  1521: 'Oracle',
  2049: 'NFS',
  3306: 'MySQL',
  3389: 'RDP',
  5432: 'PostgreSQL',
  5900: 'VNC',
  6379: 'Redis',
  8000: 'HTTP-Alt',
  8080: 'HTTP-Proxy',
  8443: 'HTTPS-Alt',
  9000: 'HTTP-Alt',
  9200: 'Elasticsearch',
  11211: 'Memcached',
  27017: 'MongoDB',
};

export function resolveServiceLabel(service: string, port: number, t: TranslateFn): string {
  const trimmed = (service || '').trim();
  if (!trimmed || trimmed.toLowerCase() === 'unknown') {
    const wellKnown = WELL_KNOWN_PORT_SERVICES[port];
    if (wellKnown) return wellKnown;
    return t('portscan.service_unknown');
  }
  return trimmed;
}

function isLocalResultIp(ip: string, localTargetSet: ReadonlySet<string>): boolean {
  const normalized = ip
    .trim()
    .toLowerCase()
    .replace(/^\[|\]$/g, '');
  if (!normalized) return false;
  if (normalized === '127.0.0.1' || normalized === 'localhost' || normalized === '::1') {
    return true;
  }
  return localTargetSet.has(normalized);
}

interface PortScanFindingRowProps {
  finding: PortScanFinding;
  resultIp: string;
  presetById: ReadonlyMap<string, RiskPortPreset>;
  canInspectProcNet: boolean;
  onCopyText: (value: string) => void;
  onInspectPortInProcNet?: (port: number) => void;
  onOpenPortInHttpRepeater?: (url: string) => void;
  t: TranslateFn;
}

const PortScanFindingRow = React.memo(function PortScanFindingRow({
  finding,
  resultIp,
  presetById,
  canInspectProcNet,
  onCopyText,
  onInspectPortInProcNet,
  onOpenPortInHttpRepeater,
  t,
}: PortScanFindingRowProps) {
  const hostPort = formatHostPort(resultIp, finding.port);
  const httpUrl = buildHttpUrlForPort(resultIp, finding.port);

  return (
    <TableRow data-vrow-id={String(finding.port)} data-testid={`portscan-finding-${finding.port}`}>
      <TableCell
        align="end"
        className="whitespace-nowrap font-mono font-semibold tabular-nums text-foreground"
      >
        {finding.port}
      </TableCell>
      <TableCell className="truncate whitespace-nowrap font-medium text-foreground">
        {resolveServiceLabel(finding.service, finding.port, t)}
      </TableCell>
      <TableCell className="truncate whitespace-nowrap text-xs text-muted-foreground">
        {resolveCategoryLabel(finding.category, presetById, t)}
      </TableCell>
      <TableCell className="whitespace-nowrap">
        <RiskLevelBadge level={finding.risk_level} t={t} />
      </TableCell>
      <TableCell className="truncate whitespace-nowrap text-xs text-muted-foreground">
        {finding.common_risk ? t('portscan.source_common') : t('portscan.source_custom')}
      </TableCell>
      <TableCell align="end" className="whitespace-nowrap">
        <div className="inline-flex items-center justify-end gap-1">
          <TooltipLabel content={t('portscan.action_copy_host_port', { target: hostPort })}>
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={t('portscan.action_copy_host_port', { target: hostPort })}
              onClick={() => onCopyText(hostPort)}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
            </Button>
          </TooltipLabel>
          {canInspectProcNet && onInspectPortInProcNet && (
            <TooltipLabel content={t('portscan.action_inspect_procnet', { port: finding.port })}>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t('portscan.action_inspect_procnet', { port: finding.port })}
                onClick={() => onInspectPortInProcNet(finding.port)}
              >
                <HugeiconsIcon icon={NetworkIcon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
          )}
          {onOpenPortInHttpRepeater && (
            <TooltipLabel content={t('portscan.action_open_repeater', { url: httpUrl })}>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t('portscan.action_open_repeater', { url: httpUrl })}
                onClick={() => onOpenPortInHttpRepeater(httpUrl)}
              >
                <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
          )}
        </div>
      </TableCell>
    </TableRow>
  );
});

export const PortScanResultsPanel: React.FC<Props> = ({
  result,
  formTargetIp,
  scanning,
  scanTargetIp,
  scanPortCount,
  scanElapsedSec,
  staleDueToError,
  localTargetSet,
  presetById,
  onCancelScan,
  onInspectPortInProcNet,
  onOpenPortInHttpRepeater,
  t,
}) => {
  const [riskFilter, setRiskFilter] = useState<RiskPortLevel | 'all'>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [sortKey, setSortKey] = useState<SortKey>('risk');
  const [sortDir, setSortDir] = useState<SortDir>('asc');

  const trimmedFormIp = formTargetIp.trim();
  const hasTargetDrift = Boolean(trimmedFormIp && trimmedFormIp !== result.ip);
  const canInspectProcNet = Boolean(
    onInspectPortInProcNet && isLocalResultIp(result.ip, localTargetSet)
  );
  const showActionsCol = true;

  const infoCount =
    result.summary.info_count ??
    Math.max(
      0,
      result.summary.open_count -
        result.summary.critical_count -
        result.summary.high_count -
        result.summary.medium_count
    );

  const filteredFindings = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const matched = result.findings.filter((item) => {
      if (riskFilter !== 'all' && item.risk_level !== riskFilter) return false;
      if (!q) return true;
      const serviceText = resolveServiceLabel(item.service, item.port, t).toLowerCase();
      const catText = resolveCategoryLabel(item.category, presetById, t).toLowerCase();
      return (
        String(item.port).includes(q) ||
        serviceText.includes(q) ||
        catText.includes(q) ||
        item.risk_level.includes(q)
      );
    });

    return matched.sort((a: PortScanFinding, b: PortScanFinding) => {
      if (sortKey === 'port') {
        const diff = a.port - b.port;
        return sortDir === 'asc' ? diff : -diff;
      }
      const weightDiff = RISK_SORT_WEIGHT[a.risk_level] - RISK_SORT_WEIGHT[b.risk_level];
      if (weightDiff !== 0) return sortDir === 'asc' ? weightDiff : -weightDiff;
      return a.port - b.port;
    });
  }, [presetById, result.findings, riskFilter, searchQuery, sortDir, sortKey, t]);

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
      return;
    }
    setSortKey(key);
    setSortDir('asc');
  };

  const toggleRiskFilter = (level: RiskPortLevel) => {
    setRiskFilter((prev) => (prev === level ? 'all' : level));
  };

  const handleCopyText = useCallback(
    async (value: string) => {
      const ok = await copyText(value);
      if (!ok) {
        pushToast(t('portscan.toast_copy_failed'), 'error');
        return;
      }
      pushToast(t('portscan.toast_copied_single', { target: value }), 'success');
    },
    [t]
  );

  const handleCopyTextSync = useCallback(
    (value: string) => {
      void handleCopyText(value);
    },
    [handleCopyText]
  );

  const findingsResetKey = `${result.ip}:${riskFilter}:${searchQuery}:${sortKey}:${sortDir}`;
  const {
    viewportCallbackRef: findingsViewportRef,
    tbodyRef: findingsTbodyRef,
    virtualLayout: findingsVirtualLayout,
  } = useVirtualTableRows({
    items: filteredFindings,
    getItemId: (item) => String(item.port),
    estimatedRowHeight: 40,
    overscan: 16,
    headerHeight: 40,
    defaultViewportHeight: 460,
    resetKey: findingsResetKey,
  });

  const visibleFindings = useMemo(
    () => filteredFindings.slice(findingsVirtualLayout.startIndex, findingsVirtualLayout.endIndex),
    [filteredFindings, findingsVirtualLayout.endIndex, findingsVirtualLayout.startIndex]
  );

  const hasActiveFilter = riskFilter !== 'all' || searchQuery.trim().length > 0;
  const dimmed = scanning || staleDueToError;

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="portscan-results"
    >
      {scanning && (
        <div
          role="status"
          aria-live="polite"
          data-testid="portscan-inflight-banner"
          className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/8 px-3 py-2 text-xs text-foreground"
        >
          <div className="flex items-center gap-2">
            <Spinner className="size-4 text-primary" />
            <span className="font-medium tabular-nums">
              {t('portscan.scanning_banner', {
                ip: scanTargetIp,
                count: scanPortCount,
                elapsed: scanElapsedSec,
              })}
            </span>
          </div>
          <div className="flex items-center gap-2">
            <Badge variant="outline" className="text-2xs text-muted-foreground">
              {t('portscan.stale_results_badge')}
            </Badge>
            <Button type="button" variant="outline" size="xs" onClick={onCancelScan}>
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
              <span>{t('portscan.cancel')}</span>
            </Button>
          </div>
        </div>
      )}

      <div
        className={cn(
          'flex min-h-0 flex-1 flex-col gap-3 overflow-hidden transition-opacity',
          dimmed && 'opacity-55',
          scanning && 'pointer-events-none'
        )}
      >
        <div className="@container shrink-0">
          <div className="relative grid grid-cols-2 overflow-hidden rounded-lg border border-border bg-card @md:grid-cols-5">
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-0 z-10 grid grid-cols-2 @md:grid-cols-5"
            >
              <span className="border-e border-b border-border/60 @md:border-b-0" />
              <span className="border-b border-border/60 @md:border-e @md:border-b-0" />
              <span className="border-e border-b border-border/60 @md:border-b-0" />
              <span className="border-b border-border/60 @md:border-e @md:border-b-0" />
            </div>
            <button
              type="button"
              aria-pressed={riskFilter === 'all'}
              onClick={() => setRiskFilter('all')}
              data-testid="portscan-filter-all"
              className={cn(
                'flex h-9 items-center justify-center gap-2 px-3 py-2 text-start transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
                riskFilter === 'all' ? 'bg-muted/70' : 'bg-card hover:bg-muted/40'
              )}
            >
              <span className="truncate text-2xs font-medium text-muted-foreground">
                {t('portscan.summary_open')}
              </span>
              <span
                className="shrink-0 font-mono text-2xs font-medium tabular-nums text-foreground"
                data-testid="portscan-open-count"
              >
                {result.summary.open_count}
              </span>
            </button>

            <button
              type="button"
              aria-pressed={riskFilter === 'critical'}
              onClick={() => toggleRiskFilter('critical')}
              data-testid="portscan-filter-critical"
              className={cn(
                'flex h-9 items-center justify-center gap-2 px-3 py-2 text-start transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
                riskFilter === 'critical' ? 'bg-destructive/12' : 'bg-card hover:bg-destructive/8'
              )}
            >
              <span className="flex min-w-0 items-center gap-1 truncate text-2xs font-medium text-destructive">
                <RiskLevelIcon level="critical" />
                <span className="truncate">{t('portscan.summary_critical')}</span>
              </span>
              <span className="shrink-0 font-mono text-2xs font-medium tabular-nums text-destructive">
                {result.summary.critical_count}
              </span>
            </button>

            <button
              type="button"
              aria-pressed={riskFilter === 'high'}
              onClick={() => toggleRiskFilter('high')}
              data-testid="portscan-filter-high"
              className={cn(
                'flex h-9 items-center justify-center gap-2 px-3 py-2 text-start transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
                riskFilter === 'high' ? 'bg-status-warn/12' : 'bg-card hover:bg-status-warn/8'
              )}
            >
              <span className="flex min-w-0 items-center gap-1 truncate text-2xs font-medium text-status-warn">
                <RiskLevelIcon level="high" />
                <span className="truncate">{t('portscan.summary_high')}</span>
              </span>
              <span className="shrink-0 font-mono text-2xs font-medium tabular-nums text-status-warn">
                {result.summary.high_count}
              </span>
            </button>

            <button
              type="button"
              aria-pressed={riskFilter === 'medium'}
              onClick={() => toggleRiskFilter('medium')}
              data-testid="portscan-filter-medium"
              className={cn(
                'flex h-9 items-center justify-center gap-2 px-3 py-2 text-start transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
                riskFilter === 'medium' ? 'bg-status-info/12' : 'bg-card hover:bg-status-info/8'
              )}
            >
              <span className="flex min-w-0 items-center gap-1 truncate text-2xs font-medium text-status-info">
                <RiskLevelIcon level="medium" />
                <span className="truncate">{t('portscan.summary_medium')}</span>
              </span>
              <span className="shrink-0 font-mono text-2xs font-medium tabular-nums text-status-info">
                {result.summary.medium_count}
              </span>
            </button>

            <button
              type="button"
              aria-pressed={riskFilter === 'info'}
              onClick={() => toggleRiskFilter('info')}
              data-testid="portscan-filter-info"
              className={cn(
                'col-span-2 flex h-9 items-center justify-center gap-2 px-3 py-2 text-start transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/50 @md:col-span-1',
                riskFilter === 'info' ? 'bg-muted/70' : 'bg-card hover:bg-muted/40'
              )}
            >
              <span className="flex min-w-0 items-center gap-1 truncate text-2xs font-medium text-muted-foreground">
                <RiskLevelIcon level="info" />
                <span className="truncate">{t('portscan.summary_info')}</span>
              </span>
              <span className="shrink-0 font-mono text-2xs font-medium tabular-nums text-foreground">
                {infoCount}
              </span>
            </button>
          </div>
        </div>

        {result.truncated && (
          <Alert className="shrink-0 rounded-lg py-2">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4" />
            <AlertDescription className="text-xs">
              {t('portscan.truncated_banner', {
                checked: result.summary.checked_count,
                total: result.summary.total_requested,
              })}
            </AlertDescription>
          </Alert>
        )}

        <PortScanEnhancedSections result={result} t={t} />

        <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-card">
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/80 px-3 py-2">
            <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs">
              <div className="flex items-center gap-1" data-testid="portscan-result-target">
                <span className="text-muted-foreground">{t('portscan.result_target')}:</span>
                <span className="font-mono font-semibold text-foreground">{result.ip}</span>
                <TooltipLabel content={t('portscan.action_copy_host_port', { target: result.ip })}>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t('portscan.action_copy_host_port', { target: result.ip })}
                    onClick={() => void handleCopyText(result.ip)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                  </Button>
                </TooltipLabel>
              </div>

              {hasTargetDrift && (
                <Badge
                  variant="outline"
                  className="border-status-warn/35 bg-status-warn/10 text-2xs text-status-warn"
                  data-testid="portscan-target-drift"
                >
                  {t('portscan.result_target_drift', { ip: result.ip })}
                </Badge>
              )}

              {staleDueToError && !scanning && (
                <Badge variant="outline" className="text-2xs text-muted-foreground">
                  {t('portscan.stale_results_badge')}
                </Badge>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-1">
              <div className="flex items-baseline gap-2 font-mono text-2xs tabular-nums text-muted-foreground">
                <span>{`${t('portscan.summary_checked')} ${result.summary.checked_count}/${result.summary.total_requested}`}</span>
                <span className="text-muted-foreground/50" aria-hidden="true">
                  ·
                </span>
                <span>{`${result.duration_ms} ms`}</span>
                {result.backend && (
                  <>
                    <span className="text-muted-foreground/50" aria-hidden="true">
                      ·
                    </span>
                    <TooltipLabel content={t('portscan.result_backend_tooltip')}>
                      <span
                        tabIndex={0}
                        className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {result.backend}
                      </span>
                    </TooltipLabel>
                  </>
                )}
              </div>

              {result.findings.length > 0 && (
                <div className="flex items-center gap-2">
                  {hasActiveFilter && (
                    <span className="text-2xs tabular-nums text-muted-foreground">
                      {t('portscan.filter_showing', {
                        shown: filteredFindings.length,
                        total: result.findings.length,
                      })}
                    </span>
                  )}
                  <div className="relative w-44 sm:w-52">
                    <HugeiconsIcon
                      icon={Search01Icon}
                      strokeWidth={2}
                      className="size-4 pointer-events-none absolute top-1/2 start-2 -translate-y-1/2 text-muted-foreground"
                    />
                    <Input
                      size="sm"
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                      aria-label={t('portscan.filter_placeholder')}
                      placeholder={t('portscan.filter_placeholder')}
                      className="ps-8 text-xs"
                      data-testid="portscan-filter-input"
                    />
                  </div>
                  {hasActiveFilter && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      onClick={() => {
                        setRiskFilter('all');
                        setSearchQuery('');
                      }}
                    >
                      {t('portscan.filter_clear')}
                    </Button>
                  )}
                </div>
              )}
            </div>
          </div>

          {result.findings.length === 0 ? (
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col items-center justify-center gap-2 py-8 text-center"
              padContent={false}
            >
              <div
                role="status"
                aria-live="polite"
                className="flex flex-col items-center justify-center gap-2 px-4"
              >
                <HugeiconsIcon
                  icon={ShieldCheckIcon}
                  size={28}
                  strokeWidth={1.8}
                  className="text-status-ok"
                />
                <div className="text-sm font-medium text-foreground">
                  {t('portscan.no_open_title')}
                </div>
                <div className="text-xs text-muted-foreground">
                  {t('portscan.no_open_desc', {
                    ip: result.ip,
                    checked: result.summary.checked_count,
                  })}
                </div>
              </div>
            </ScrollArea>
          ) : filteredFindings.length === 0 ? (
            <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 p-6 text-center">
              <div className="text-sm font-medium text-foreground">
                {t('portscan.filter_empty_title')}
              </div>
              <div className="text-xs text-muted-foreground">
                {t('portscan.filter_empty_desc', { total: result.findings.length })}
              </div>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => {
                  setRiskFilter('all');
                  setSearchQuery('');
                }}
              >
                {t('portscan.filter_clear')}
              </Button>
            </div>
          ) : (
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1"
              viewportRef={findingsViewportRef}
              viewportClassName="pe-4 pb-4"
              viewportProps={{ 'data-testid': 'portscan-results-scroll' }}
            >
              <Table className="min-w-[600px] table-fixed" containerClassName="overflow-visible">
                <colgroup>
                  <col className="w-24" />
                  <col />
                  <col />
                  <col className="w-28" />
                  <col className="w-32" />
                  {showActionsCol && <col className="w-28" />}
                </colgroup>
                <TableHeader className="sticky top-0 z-10 bg-card">
                  <TableRow>
                    <TableHead
                      align="end"
                      className="w-24"
                      aria-sort={
                        sortKey === 'port'
                          ? sortDir === 'asc'
                            ? 'ascending'
                            : 'descending'
                          : 'none'
                      }
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort('port')}
                        aria-label={t('portscan.sort_port')}
                        className="inline-flex items-center gap-1 font-medium text-foreground/90 hover:text-foreground focus-visible:underline focus-visible:outline-none"
                      >
                        <span>{t('portscan.col_port')}</span>
                        {sortKey === 'port' && (
                          <HugeiconsIcon
                            icon={ArrowDown01Icon}
                            size={12}
                            strokeWidth={2}
                            className={cn(sortDir === 'asc' && 'rotate-180')}
                          />
                        )}
                      </button>
                    </TableHead>
                    <TableHead>{t('portscan.col_service')}</TableHead>
                    <TableHead>{t('portscan.col_category')}</TableHead>
                    <TableHead
                      className="w-28"
                      aria-sort={
                        sortKey === 'risk'
                          ? sortDir === 'asc'
                            ? 'ascending'
                            : 'descending'
                          : 'none'
                      }
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort('risk')}
                        aria-label={t('portscan.sort_risk')}
                        className="inline-flex items-center gap-1 font-medium text-foreground/90 hover:text-foreground focus-visible:underline focus-visible:outline-none"
                      >
                        <span>{t('portscan.col_risk')}</span>
                        {sortKey === 'risk' && (
                          <HugeiconsIcon
                            icon={ArrowDown01Icon}
                            size={12}
                            strokeWidth={2}
                            className={cn(sortDir === 'desc' && 'rotate-180')}
                          />
                        )}
                      </button>
                    </TableHead>
                    <TableHead className="w-32">{t('portscan.col_source')}</TableHead>
                    {showActionsCol && (
                      <TableHead align="end" className="w-28">
                        {t('portscan.col_actions')}
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody ref={findingsTbodyRef}>
                  {findingsVirtualLayout.topSpacerHeight > 0 && (
                    <tr aria-hidden="true" className="border-0">
                      <td
                        colSpan={showActionsCol ? 6 : 5}
                        style={{ height: findingsVirtualLayout.topSpacerHeight, padding: 0 }}
                      />
                    </tr>
                  )}
                  {visibleFindings.map((finding) => (
                    <PortScanFindingRow
                      key={finding.port}
                      finding={finding}
                      resultIp={result.ip}
                      presetById={presetById}
                      canInspectProcNet={canInspectProcNet}
                      onCopyText={handleCopyTextSync}
                      onInspectPortInProcNet={onInspectPortInProcNet}
                      onOpenPortInHttpRepeater={onOpenPortInHttpRepeater}
                      t={t}
                    />
                  ))}
                  {findingsVirtualLayout.bottomSpacerHeight > 0 && (
                    <tr aria-hidden="true" className="border-0">
                      <td
                        colSpan={showActionsCol ? 6 : 5}
                        style={{ height: findingsVirtualLayout.bottomSpacerHeight, padding: 0 }}
                      />
                    </tr>
                  )}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </div>
      </div>
    </div>
  );
};
