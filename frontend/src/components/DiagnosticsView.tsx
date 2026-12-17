import React, { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Copy01Icon,
  Download01Icon,
  Folder01Icon,
  InformationCircleIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import {
  flattenRuntimeProperties,
  formatBytes,
  formatTimestamp,
  formatUptimeSeconds,
  type SysInfoSnapshotData,
} from '@/components/diagnostics/formatters';
import { KeyValueList } from '@/components/diagnostics/KeyValueList';
import { MemoryCharts, type DonutMetric } from '@/components/diagnostics/MemoryCharts';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { usePageScrollRegistry } from '@/components/ui/page-scroll-context';
import {
  ScrollArea,
  scrollDocumentToElement,
  type ScrollLandmark,
} from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { extractSentencePreview, getEffectiveCssZoom } from '@/lib/scrollManager';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushNotification } from '@/components/ui/notifications';
import { dismissToast, pushProgressToast, pushToast, resolveToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import type { CollectionRun, Site, Snapshot } from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  onRefreshSites: () => Promise<void>;
  onLatestSnapshotLoaded?: (data: SysInfoSnapshotData | null) => void;
  onOpenPathInFiles?: (path: string) => void;
}

function thresholdColor(pct: number, defaultToken: string): string {
  if (pct >= 90) return 'var(--destructive)';
  if (pct >= 75) return 'var(--status-warn)';
  return defaultToken;
}

function fmtText(v: unknown, t: TranslateFn, fallback = '-'): string {
  if (v === undefined || v === null || v === '') return fallback;
  if (typeof v === 'boolean') return v ? t('common.yes') : t('common.no');
  if (Array.isArray(v)) return v.length ? v.join(', ') : fallback;
  if (typeof v === 'string' || typeof v === 'number' || typeof v === 'bigint') return String(v);
  try {
    return JSON.stringify(v);
  } catch {
    return fallback;
  }
}

/* ==================== OsWidget ==================== */
const OsWidget = memo(function OsWidget({ data }: { data: SysInfoSnapshotData }) {
  const { t } = useI18n();
  const host = data.host ?? {};
  const container = data.container;
  const runtime = data.runtime ?? {};
  const meta = data.meta;

  const hostname = fmtText(host.hostname, t);
  const platform = host.os_family
    ? runtime.bitness
      ? `${host.os_family} (${t('diag.bitness', { bits: runtime.bitness })})`
      : host.os_family
    : '-';
  const osName = fmtText(host.os_name, t);
  const archText = host.arch
    ? host.cpu_cores
      ? t('diag.arch_cores', { arch: host.arch, cores: host.cpu_cores })
      : host.arch
    : '-';
  const kernelVersion =
    host.kernel_version && host.os_version && host.kernel_version !== host.os_version
      ? `${host.os_version} (${host.kernel_version})`
      : fmtText(host.kernel_version || host.os_version, t);

  const loadAvgText =
    host.load_avg && host.load_avg.length > 0
      ? host.load_avg.map((n) => n.toFixed(2)).join(' / ')
      : null;

  const extraSpecs: Array<{ label: string; value: string; mono?: boolean }> = [
    { label: t('diag.kernel'), value: kernelVersion, mono: true },
  ];
  if (host.uptime_sec !== undefined) {
    extraSpecs.push({ label: t('diag.uptime'), value: formatUptimeSeconds(host.uptime_sec) });
  }
  if (loadAvgText) {
    extraSpecs.push({ label: t('diag.load'), value: loadAvgText, mono: true });
  }
  if (host.total_memory_bytes !== undefined) {
    extraSpecs.push({
      label: t('diag.host_memory'),
      value:
        host.free_memory_bytes !== undefined
          ? t('diag.host_memory_free', {
              free: formatBytes(host.free_memory_bytes),
              total: formatBytes(host.total_memory_bytes),
            })
          : formatBytes(host.total_memory_bytes),
      mono: true,
    });
  }
  if (container?.cgroup_mem_limit_bytes !== undefined) {
    extraSpecs.push({
      label: t('diag.cgroup_memory'),
      value: `${
        container.cgroup_mem_usage_bytes !== undefined
          ? `${formatBytes(container.cgroup_mem_usage_bytes)} / `
          : ''
      }${formatBytes(container.cgroup_mem_limit_bytes)}`,
      mono: true,
    });
  }
  if (container?.k8s_namespace) {
    extraSpecs.push({
      label: t('diag.kubernetes'),
      value: `${container.k8s_namespace}${container.k8s_pod_name ? ` / ${container.k8s_pod_name}` : ''}`,
      mono: true,
    });
  }

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('diag.os')}</ZhHeadingText>
        </h2>
        <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
          {container?.is_container && (
            <span className="font-medium text-primary">
              {container.k8s_detected
                ? t('diag.kubernetes')
                : fmtText(container.runtime, t, t('diag.container_fallback'))}
              {container.cgroup_version ? ` · cgroup v${container.cgroup_version}` : ''}
            </span>
          )}
          {meta?.probe_duration_ms !== undefined && meta.probe_duration_ms > 0 && (
            <span className="font-mono tabular-nums">
              {meta.probe_duration_ms}
              {'\u00A0'}ms
            </span>
          )}
        </div>
      </div>

      <TooltipGroup
        side="top"
        sideOffset={4}
        className="grid grid-cols-2 gap-x-6 gap-y-3 lg:grid-cols-4"
      >
        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.hostname')}</div>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground"
            content={hostname !== '-' ? hostname : undefined}
          >
            {hostname}
          </TruncatedTooltip>
        </div>
        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.platform')}</div>
          <div className="truncate text-sm font-medium text-foreground">{platform}</div>
        </div>
        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.os_name')}</div>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground"
            content={osName !== '-' ? osName : undefined}
          >
            {osName}
          </TruncatedTooltip>
        </div>
        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.architecture')}</div>
          <div className="truncate text-sm font-medium text-foreground">{archText}</div>
        </div>
      </TooltipGroup>

      <TooltipGroup
        side="top"
        sideOffset={4}
        className="grid grid-cols-1 gap-x-6 gap-y-2 pt-1 sm:grid-cols-2 lg:grid-cols-4"
      >
        {extraSpecs.map((item) => (
          <div key={item.label} className="min-w-0">
            <div className="text-[11px] text-muted-foreground">{item.label}</div>
            <TruncatedTooltip
              as="div"
              className={cn('text-xs text-foreground', item.mono && 'font-mono tabular-nums')}
              content={item.value}
            >
              {item.value}
            </TruncatedTooltip>
          </div>
        ))}
      </TooltipGroup>
    </section>
  );
});

/* ==================== ProcessWidget ==================== */
const ProcessWidget = memo(function ProcessWidget({
  data,
  onOpenPathInFiles,
}: {
  data: SysInfoSnapshotData;
  onOpenPathInFiles?: (path: string) => void;
}) {
  const { t } = useI18n();
  const proc = data.process ?? {};
  const rt = data.runtime ?? {};
  const fs = data.filesystem ?? {};
  const caps = data.capabilities ?? {};
  const identity = data.identity ?? {};

  const runtimeVer = `${fmtText(rt.language, t)} ${fmtText(rt.language_version, t)}`.trim();
  const userDisplay = proc.user
    ? proc.uid !== undefined
      ? `${proc.user} (${proc.uid})`
      : proc.user
    : proc.uid !== undefined
      ? `uid:${proc.uid}`
      : '-';
  const pidDisplay = proc.pid !== undefined ? String(proc.pid) : '-';
  const uptimeDisplay =
    proc.uptime_sec !== undefined
      ? formatUptimeSeconds(proc.uptime_sec)
      : proc.max_execution_time_sec !== undefined
        ? t('diag.max_exec_sec', { sec: proc.max_execution_time_sec })
        : '-';

  const jvmArgs = rt.details?.jvm?.input_args;
  const configPaths = rt.config_paths;

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          {t('diag.process_runtime')}
        </h2>
        <div className="flex flex-wrap items-center gap-3 text-xs">
          {rt.framework && <span className="text-muted-foreground">{rt.framework}</span>}
          {rt.sapi_or_host && rt.sapi_or_host !== rt.framework && (
            <span className="font-mono text-muted-foreground">{rt.sapi_or_host}</span>
          )}
          {proc.is_privileged === true && (
            <span className="font-medium text-destructive">{t('diag.privileged_root')}</span>
          )}
        </div>
      </div>

      <div className="grid grid-cols-2 gap-x-6 gap-y-3 lg:grid-cols-4">
        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.runtime')}</div>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground"
            data-testid="snap-runtime-version"
            content={runtimeVer}
          >
            {runtimeVer}
          </TruncatedTooltip>
          {rt.implementation && (
            <TruncatedTooltip
              as="div"
              className="text-[11px] text-muted-foreground"
              content={rt.implementation}
            >
              {rt.implementation}
            </TruncatedTooltip>
          )}
        </div>

        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.user')}</div>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground"
            content={userDisplay}
          >
            {userDisplay}
          </TruncatedTooltip>
          {proc.group && (
            <div className="truncate text-[11px] text-muted-foreground">{proc.group}</div>
          )}
        </div>

        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.pid')}</div>
          <div className="font-mono text-sm font-semibold tabular-nums text-foreground">
            {pidDisplay}
          </div>
          {(proc.ppid !== undefined || proc.thread_count !== undefined) && (
            <div className="truncate font-mono text-[11px] tabular-nums text-muted-foreground">
              {proc.ppid !== undefined ? `PPID ${proc.ppid}` : ''}
              {proc.ppid !== undefined && proc.thread_count !== undefined ? ' · ' : ''}
              {proc.thread_count !== undefined
                ? t('diag.threads_count', { count: proc.thread_count })
                : ''}
            </div>
          )}
        </div>

        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">
            {proc.uptime_sec !== undefined ? t('diag.uptime') : t('diag.execution_limit')}
          </div>
          <div className="truncate text-sm font-medium text-foreground">{uptimeDisplay}</div>
          {proc.cpu_time_ms !== undefined && (
            <div className="truncate font-mono text-[11px] tabular-nums text-muted-foreground">
              CPU {(proc.cpu_time_ms / 1000).toFixed(2)}s
            </div>
          )}
        </div>
      </div>

      <div className="grid grid-cols-1 gap-x-6 gap-y-3 pt-1 md:grid-cols-2">
        <div className="min-w-0">
          <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
            <span>{t('diag.working_dir')}</span>
            {fs.working_dir && (
              <>
                <TooltipLabel content={t('diag.copy_path')}>
                  <button
                    type="button"
                    aria-label={t('diag.copy_path')}
                    className="text-muted-foreground/70 hover:text-foreground"
                    onClick={async () => {
                      if (await copyText(fs.working_dir!)) {
                        pushToast(t('diag.toast_copied_cwd'), 'success');
                      }
                    }}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </TooltipLabel>
                {onOpenPathInFiles && (
                  <TooltipLabel content={t('diag.open_in_files')}>
                    <button
                      type="button"
                      className="inline-flex items-center gap-1 text-primary hover:underline"
                      onClick={() => onOpenPathInFiles(fs.working_dir!)}
                    >
                      <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-3" />
                      {t('diag.files_btn')}
                    </button>
                  </TooltipLabel>
                )}
              </>
            )}
          </div>
          <div className="font-mono text-xs wrap-anywhere text-foreground">
            {fmtText(fs.working_dir, t)}
          </div>
        </div>

        <div className="min-w-0">
          <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
            <span>{t('diag.temp_dir')}</span>
            {fs.temp_writable !== undefined && (
              <span className={fs.temp_writable ? 'text-status-ok' : 'text-status-warn'}>
                {fs.temp_writable ? t('diag.writable') : t('diag.readonly')}
              </span>
            )}
            {fs.temp_dir && onOpenPathInFiles && (
              <TooltipLabel content={t('diag.open_in_files')}>
                <button
                  type="button"
                  className="inline-flex items-center gap-1 text-primary hover:underline"
                  onClick={() => onOpenPathInFiles(fs.temp_dir!)}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-3" />
                  {t('diag.files_btn')}
                </button>
              </TooltipLabel>
            )}
          </div>
          <div className="font-mono text-xs wrap-anywhere text-foreground">
            {fmtText(fs.temp_dir, t)}
          </div>
        </div>

        <div className="min-w-0">
          <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
            <span>{t('diag.app_root')}</span>
            {fs.app_root && (
              <>
                <TooltipLabel content={t('diag.copy_path')}>
                  <button
                    type="button"
                    aria-label={t('diag.copy_path')}
                    className="text-muted-foreground/70 hover:text-foreground"
                    onClick={async () => {
                      if (await copyText(fs.app_root!)) {
                        pushToast(t('diag.toast_copied_app_root'), 'success');
                      }
                    }}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </TooltipLabel>
                {onOpenPathInFiles && (
                  <TooltipLabel content={t('diag.open_in_files')}>
                    <button
                      type="button"
                      className="inline-flex items-center gap-1 text-primary hover:underline"
                      onClick={() => onOpenPathInFiles(fs.app_root!)}
                    >
                      <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-3" />
                      {t('diag.files_btn')}
                    </button>
                  </TooltipLabel>
                )}
              </>
            )}
          </div>
          <div className="font-mono text-xs wrap-anywhere text-foreground select-text">
            {fmtText(fs.app_root, t)}
          </div>
        </div>

        <div className="min-w-0">
          <div className="text-[11px] text-muted-foreground">{t('diag.staging_fingerprint')}</div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-xs wrap-anywhere text-foreground select-text">
            <span>
              <span className="font-sans text-[11px] text-muted-foreground">
                {t('diag.field_load_mode')}:{' '}
              </span>
              {fmtText(caps.staging_mode, t)}
            </span>
            <span>
              <span className="font-sans text-[11px] text-muted-foreground">
                {t('diag.field_cap_hash')}:{' '}
              </span>
              {fmtText(caps.capabilities_hash, t)}
            </span>
            {identity.instance_fingerprint && (
              <span>
                <span className="font-sans text-[11px] text-muted-foreground">
                  {t('diag.field_instance_fp')}:{' '}
                </span>
                {identity.instance_fingerprint}
              </span>
            )}
          </div>
        </div>

        {jvmArgs && jvmArgs.length > 0 && (
          <div className="min-w-0 md:col-span-2">
            <div className="text-[11px] text-muted-foreground">{t('diag.jvm_args')}</div>
            <code className="font-mono text-xs wrap-anywhere text-muted-foreground">
              {jvmArgs.join(' ')}
            </code>
          </div>
        )}

        {configPaths && configPaths.length > 0 && (
          <div className="min-w-0 md:col-span-2">
            <div className="text-[11px] text-muted-foreground">{t('diag.config_paths')}</div>
            <div className="font-mono text-xs wrap-anywhere text-foreground select-text">
              {configPaths.join('  |  ')}
            </div>
          </div>
        )}

        {fs.open_basedir && (
          <div className="min-w-0 md:col-span-2">
            <div className="text-[11px] text-muted-foreground">{t('diag.php_open_basedir')}</div>
            <div className="font-mono text-xs wrap-anywhere text-foreground">{fs.open_basedir}</div>
          </div>
        )}

        {rt.details?.php?.ini_loaded_file && (
          <div className="min-w-0 md:col-span-2">
            <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
              <span>{t('diag.php_ini')}</span>
              {onOpenPathInFiles && (
                <TooltipLabel content={t('diag.open_parent_in_files')}>
                  <button
                    type="button"
                    className="inline-flex items-center gap-1 text-primary hover:underline"
                    onClick={() => {
                      const p = rt.details!.php!.ini_loaded_file!;
                      const dir = p.includes('/') ? p.slice(0, p.lastIndexOf('/')) || '/' : p;
                      onOpenPathInFiles(dir);
                    }}
                  >
                    <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-3" />
                    {t('diag.files_btn')}
                  </button>
                </TooltipLabel>
              )}
            </div>
            <div className="font-mono text-xs wrap-anywhere text-foreground">
              {rt.details.php.ini_loaded_file}
            </div>
          </div>
        )}
      </div>
    </section>
  );
});

/* ==================== MemoryWidget ==================== */
const MemoryWidget = memo(function MemoryWidget({ data }: { data: SysInfoSnapshotData }) {
  const { t } = useI18n();
  const rt = data.runtime ?? {};
  const mem = data.memory ?? {};
  const container = data.container;
  const lang = (rt.language || '').toLowerCase();
  const model = mem.model || 'unavailable';

  const isJava = lang === 'java';
  const isDotnet = lang === 'dotnet';
  const isNode = lang === 'nodejs' || lang === 'node';
  const isRequestScoped = model === 'request_scoped';
  const memoryUnavailable = !data.memory || model === 'unavailable';

  const title = isRequestScoped
    ? t('diag.mem_php_title')
    : isJava
      ? t('diag.mem_jvm_title')
      : isDotnet
        ? t('diag.mem_dotnet_title')
        : isNode
          ? t('diag.mem_node_title')
          : t('diag.mem_runtime_title');

  const { primaryDonut, secondaryDonut, headlinePct, rows } = useMemo(() => {
    const rtVal = data.runtime ?? {};
    const memVal = data.memory ?? {};
    const statRows: Array<{ label: string; value: string; divider?: boolean }> = [];
    let primary: DonutMetric;
    let secondary: DonutMetric | null = null;
    let pctNum = 0;

    if (isRequestScoped) {
      const alloc = memVal.request_allocated_bytes ?? 0;
      const peak = memVal.request_peak_bytes ?? alloc;
      const limit = memVal.request_limit_bytes ?? 0;
      pctNum = limit > 0 ? (peak / limit) * 100 : 0;
      const pctStr = pctNum.toFixed(1);
      primary = {
        label: t('diag.mem_req_peak_short'),
        used: peak,
        total: limit > 0 ? limit : Math.max(peak, 1),
        usagePercent: limit > 0 ? pctStr : '-',
        strokeColor: thresholdColor(pctNum, 'var(--chart-3)'),
        testId: 'heap-used',
      };
      statRows.push({
        label: t('diag.mem_req_allocated'),
        value: formatBytes(memVal.request_allocated_bytes),
      });
      statRows.push({
        label: t('diag.mem_req_peak'),
        value: formatBytes(memVal.request_peak_bytes),
      });
      statRows.push({ label: 'memory_limit', value: formatBytes(memVal.request_limit_bytes) });
      if (rtVal.details?.php?.opcache) {
        const oc = rtVal.details.php.opcache;
        statRows.push({
          label: 'OPcache',
          value: oc.enabled
            ? `${
                oc.hit_rate_pct !== undefined
                  ? t('diag.mem_opcache_hit', { pct: oc.hit_rate_pct })
                  : t('diag.mem_enabled')
              }${oc.mem_used_bytes !== undefined ? ` · ${formatBytes(oc.mem_used_bytes)}` : ''}`
            : t('diag.mem_disabled'),
          divider: true,
        });
      }
    } else {
      const heapUsed = memVal.heap_used_bytes ?? 0;
      const heapMax = memVal.heap_max_bytes ?? memVal.heap_committed_bytes ?? memVal.rss_bytes ?? 0;
      pctNum =
        memVal.heap_utilization_pct !== undefined
          ? memVal.heap_utilization_pct
          : heapMax > 0
            ? (heapUsed / heapMax) * 100
            : 0;
      const pctStr = pctNum.toFixed(1);
      primary = {
        label: isJava
          ? t('diag.mem_heap_short')
          : isDotnet
            ? t('diag.mem_managed_short')
            : t('diag.mem_v8_short'),
        used: heapUsed,
        total: heapMax,
        usagePercent: pctStr,
        strokeColor: thresholdColor(pctNum, isJava ? 'var(--primary)' : 'var(--status-ok)'),
        testId: 'heap-used',
      };

      statRows.push({
        label: t('diag.mem_heap_used'),
        value: formatBytes(memVal.heap_used_bytes),
      });
      if (memVal.heap_committed_bytes !== undefined) {
        statRows.push({
          label: t('diag.mem_heap_committed'),
          value: formatBytes(memVal.heap_committed_bytes),
        });
      }
      if (memVal.heap_max_bytes !== undefined) {
        statRows.push({
          label: t('diag.mem_heap_max'),
          value: formatBytes(memVal.heap_max_bytes),
        });
      }
      if (memVal.non_heap_used_bytes !== undefined) {
        statRows.push({
          label: t('diag.mem_non_heap_used'),
          value: formatBytes(memVal.non_heap_used_bytes),
          divider: true,
        });
      }
      if (memVal.rss_bytes !== undefined) {
        statRows.push({
          label: isDotnet ? t('diag.mem_working_set') : t('diag.mem_rss'),
          value: formatBytes(memVal.rss_bytes),
          divider: memVal.non_heap_used_bytes === undefined,
        });
      }
      if (isNode && rtVal.details?.node) {
        if (rtVal.details.node.external_bytes !== undefined) {
          statRows.push({
            label: t('diag.mem_external'),
            value: formatBytes(rtVal.details.node.external_bytes),
          });
        }
        if (rtVal.details.node.array_buffers_bytes !== undefined) {
          statRows.push({
            label: t('diag.mem_array_buffers'),
            value: formatBytes(rtVal.details.node.array_buffers_bytes),
          });
        }
      }
      if (memVal.gc) {
        const gc = memVal.gc;
        if (gc.total_count !== undefined) {
          statRows.push({
            label: t('diag.mem_gc_count_pause'),
            value: `${gc.total_count}${gc.total_pause_ms !== undefined ? ` / ${gc.total_pause_ms} ms` : ''}`,
            divider: true,
          });
        } else if (gc.gen0_count !== undefined) {
          statRows.push({
            label: t('diag.mem_gc_gen'),
            value: `${gc.gen0_count ?? 0} / ${gc.gen1_count ?? 0} / ${gc.gen2_count ?? 0}`,
            divider: true,
          });
        }
      }
      if (isJava && rtVal.details?.jvm) {
        if (rtVal.details.jvm.loaded_class_count !== undefined) {
          statRows.push({
            label: t('diag.mem_loaded_classes'),
            value: rtVal.details.jvm.loaded_class_count.toLocaleString(),
          });
        }
        if (
          rtVal.details.jvm.deadlocked_thread_count !== undefined &&
          rtVal.details.jvm.deadlocked_thread_count > 0
        ) {
          statRows.push({
            label: t('diag.mem_deadlocked_threads'),
            value: String(rtVal.details.jvm.deadlocked_thread_count),
          });
        }
      }
      if (isDotnet && rtVal.details?.dotnet) {
        if (
          rtVal.details.dotnet.threadpool_worker_avail !== undefined &&
          rtVal.details.dotnet.threadpool_worker_max !== undefined
        ) {
          statRows.push({
            label: t('diag.mem_threadpool_workers'),
            value: `${rtVal.details.dotnet.threadpool_worker_avail} / ${rtVal.details.dotnet.threadpool_worker_max}`,
          });
        }
        if (rtVal.details.dotnet.gc_latency_mode) {
          statRows.push({
            label: t('diag.mem_gc_mode'),
            value: `${
              memVal.gc?.server_gc ? t('diag.mem_gc_server') : t('diag.mem_gc_workstation')
            } · ${rtVal.details.dotnet.gc_latency_mode}`,
          });
        }
      }
    }

    if (
      container?.cgroup_mem_limit_bytes &&
      container.cgroup_mem_limit_bytes > 0 &&
      container.cgroup_mem_usage_bytes !== undefined
    ) {
      const cgPct = (container.cgroup_mem_usage_bytes / container.cgroup_mem_limit_bytes) * 100;
      secondary = {
        label: t('diag.mem_cgroup_short'),
        used: container.cgroup_mem_usage_bytes,
        total: container.cgroup_mem_limit_bytes,
        usagePercent: cgPct.toFixed(1),
        strokeColor: thresholdColor(cgPct, 'var(--chart-4)'),
        testId: 'cgroup-mem-used',
      };
    }

    return {
      primaryDonut: primary,
      secondaryDonut: secondary,
      headlinePct: pctNum > 0 || model !== 'unavailable' ? `${pctNum.toFixed(1)}%` : '',
      rows: statRows,
    };
  }, [data.memory, data.runtime, container, isJava, isDotnet, isNode, isRequestScoped, model, t]);

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{title}</ZhHeadingText>
        </h2>
        {!memoryUnavailable && (
          <span
            className={cn(
              'font-mono text-xs tabular-nums',
              isRequestScoped ? 'text-primary' : 'text-status-ok'
            )}
            data-testid="snap-memory-model"
          >
            {headlinePct ? `${headlinePct} · ${model}` : model}
          </span>
        )}
      </div>

      {memoryUnavailable ? (
        <EmptyState size="row" className="px-0" title={t('empty.diag_memory_unavailable')} />
      ) : (
        <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
          <MemoryCharts primary={primaryDonut} secondary={secondaryDonut} />
          <div className="flex w-full min-w-0 flex-1 flex-col gap-2">
            {rows.map((r) => (
              <div
                key={r.label}
                className={cn(
                  'flex items-baseline justify-between gap-2 text-xs',
                  r.divider && 'pt-2'
                )}
              >
                <span className="whitespace-nowrap text-muted-foreground">{r.label}</span>
                <span className="font-mono font-medium tabular-nums wrap-anywhere text-foreground">
                  {r.value}
                </span>
              </div>
            ))}
          </div>
        </div>
      )}
    </section>
  );
});

/* ==================== NetworkWidget ==================== */
const NetworkWidget = memo(function NetworkWidget({ data }: { data: SysInfoSnapshotData }) {
  const { t } = useI18n();
  const net = data.network ?? {};

  const rows = useMemo(() => {
    const netInterfaces = data.network?.interfaces ?? [];
    const netLocalIps = data.network?.local_ips ?? [];
    if (netInterfaces.length > 0) {
      return netInterfaces.map((ni) => ({
        name: ni.name,
        ips: ni.ips ?? [],
        isUp: ni.is_up !== false,
        isLoopback: Boolean(ni.is_loopback),
      }));
    }
    if (netLocalIps.length > 0) {
      return [{ name: 'local_ips', ips: netLocalIps, isUp: true, isLoopback: false }];
    }
    return [];
  }, [data.network]);

  const hasHttpMeta = Boolean(
    net.http_server_software ||
    net.http_protocol ||
    net.http_listen_port ||
    net.proxy_detected ||
    (net.affinity_cookie_names && net.affinity_cookie_names.length > 0)
  );

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('diag.network')}</ZhHeadingText>
        </h2>
        <div className="flex items-center gap-2 text-xs">
          {net.proxy_detected && (
            <span className="text-status-warn">{t('diag.proxy_detected')}</span>
          )}
          <span className="font-mono tabular-nums text-muted-foreground">{rows.length}</span>
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <ScrollArea orientation="both" className="max-h-60" viewportClassName="pr-4 pb-4">
          {rows.length > 0 ? (
            <Table containerClassName="overflow-visible">
              <TableBody>
                {rows.map((ni) => (
                  <TableRow key={ni.name}>
                    <TableCell className="w-1/3 pl-0 align-top font-medium text-foreground">
                      <div className="flex items-center gap-2">
                        <TooltipLabel content={ni.isUp ? 'UP' : 'DOWN'} touchBehavior="tap">
                          <span
                            tabIndex={0}
                            role="img"
                            aria-label={ni.isUp ? 'UP' : 'DOWN'}
                            className={cn(
                              'inline-flex size-3 shrink-0 items-center justify-center rounded-full outline-none focus-visible:ring-1 focus-visible:ring-ring/50'
                            )}
                          >
                            <span
                              aria-hidden="true"
                              className={cn(
                                'size-1.5 rounded-full',
                                ni.isUp ? 'bg-status-ok' : 'bg-muted-foreground/40'
                              )}
                            />
                          </span>
                        </TooltipLabel>
                        <span>{ni.name}</span>
                      </div>
                    </TableCell>
                    <TableCell className="pr-0 font-mono text-xs wrap-anywhere whitespace-normal text-muted-foreground">
                      {ni.ips.length > 0 ? (
                        <div className="flex flex-col gap-1">
                          {ni.ips.map((ip) => (
                            <div key={ip}>{ip}</div>
                          ))}
                        </div>
                      ) : (
                        <span>-</span>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <EmptyState size="row" className="px-0" title={t('diag.no_interfaces')} />
          )}
        </ScrollArea>

        {hasHttpMeta && (
          <div className="flex flex-col gap-1 pt-1 font-mono text-[11px] text-muted-foreground">
            {net.http_server_software && (
              <div>
                HTTP {net.http_server_software}
                {net.http_listen_port ? `:${net.http_listen_port}` : ''}
              </div>
            )}
            {net.proxy_header_names && net.proxy_header_names.length > 0 && (
              <div>
                {t('diag.net_headers')} {net.proxy_header_names.join(', ')}
              </div>
            )}
            {net.affinity_cookie_names && net.affinity_cookie_names.length > 0 && (
              <div>
                {t('diag.net_cookie')} {net.affinity_cookie_names.join(', ')}
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
});

/* ==================== FileSystemWidget ==================== */
const FileSystemWidget = memo(function FileSystemWidget({
  data,
  onOpenPathInFiles,
}: {
  data: SysInfoSnapshotData;
  onOpenPathInFiles?: (path: string) => void;
}) {
  const { t } = useI18n();
  const fs = data.filesystem ?? {};

  const processed = useMemo(() => {
    const fsMounts = data.filesystem?.mounts ?? [];
    const merged: Array<{
      path: string;
      total_bytes?: number;
      free_bytes?: number;
      writable?: boolean;
    }> = [...fsMounts];
    const seen = new Set(fsMounts.map((m) => m.path.trim().replace(/\//g, '\\').toLowerCase()));
    for (const root of data.filesystem?.file_roots ?? []) {
      const clean = root.trim();
      if (!clean) continue;
      const key = clean.replace(/\//g, '\\').toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      merged.push({ path: clean });
    }
    return merged
      .map((m) => {
        const total = m.total_bytes ?? 0;
        const free = m.free_bytes ?? 0;
        const used = Math.max(0, total - free);
        const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
        return { path: m.path, used, total, free, pct, writable: m.writable };
      })
      .sort((a, b) => {
        const aHas = a.total > 0 ? 1 : 0;
        const bHas = b.total > 0 ? 1 : 0;
        if (aHas !== bHas) return bHas - aHas;
        if (a.total !== b.total) return b.total - a.total;
        return a.path.localeCompare(b.path, undefined, { sensitivity: 'base' });
      });
  }, [data.filesystem]);

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          {t('diag.filesystems')}
        </h2>
        <span className="font-mono text-xs tabular-nums text-muted-foreground">
          {processed.length}
        </span>
      </div>

      <div className="flex flex-col gap-3">
        <ScrollArea className="max-h-56" viewportClassName="flex flex-col gap-3 pr-4">
          {processed.length > 0 ? (
            processed.map((m) => {
              const barColorClass =
                m.pct > 90 ? 'bg-destructive' : m.pct > 75 ? 'bg-status-warn' : 'bg-primary';
              return (
                <div key={m.path} className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <div className="flex min-w-0 items-center gap-2">
                      {onOpenPathInFiles ? (
                        <TooltipLabel content={t('diag.open_path_in_files', { path: m.path })}>
                          <button
                            type="button"
                            className="truncate font-mono font-medium text-foreground hover:text-primary hover:underline"
                            onClick={() => onOpenPathInFiles(m.path)}
                          >
                            {m.path}
                          </button>
                        </TooltipLabel>
                      ) : (
                        <span className="truncate font-mono font-medium text-foreground">
                          {m.path}
                        </span>
                      )}
                      {m.writable === false && (
                        <span className="font-mono text-[10px] text-muted-foreground">RO</span>
                      )}
                    </div>
                    <span className="shrink-0 font-mono text-muted-foreground tabular-nums">
                      {m.total > 0
                        ? `${formatBytes(m.used)} / ${formatBytes(m.total)} (${m.pct}%)`
                        : 'N/A'}
                    </span>
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                    <div
                      className={cn('h-full transition-all', barColorClass)}
                      style={{ width: `${m.pct}%` }}
                    />
                  </div>
                </div>
              );
            })
          ) : (
            <EmptyState size="row" className="px-0" title={t('diag.no_mounts')} />
          )}
        </ScrollArea>

        {fs.known_log_dirs && fs.known_log_dirs.length > 0 && (
          <div className="flex flex-wrap gap-3 pt-1">
            {fs.known_log_dirs.map((dir) =>
              onOpenPathInFiles ? (
                <TooltipLabel key={dir} content={t('diag.open_path_in_files', { path: dir })}>
                  <button
                    type="button"
                    onClick={() => onOpenPathInFiles(dir)}
                    className="inline-flex items-center gap-1 font-mono text-[11px] text-primary hover:underline"
                  >
                    <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-3" />
                    {dir}
                  </button>
                </TooltipLabel>
              ) : (
                <span key={dir} className="font-mono text-[11px] text-muted-foreground">
                  {dir}
                </span>
              )
            )}
          </div>
        )}
      </div>
    </section>
  );
});

/* ==================== CapabilitiesAndExtensionsPanel ==================== */
const CapabilitiesAndExtensionsPanel = memo(function CapabilitiesAndExtensionsPanel({
  data,
}: {
  data: SysInfoSnapshotData;
}) {
  const { t } = useI18n();
  const [modFilter, setModFilter] = useState('');
  const [expandDisabledFns, setExpandDisabledFns] = useState(false);
  const caps = data.capabilities;
  const ext = data.extensions;

  const capFlags = useMemo(() => {
    if (!caps) return [];
    return [
      { label: t('diag.cap_memory_resident'), on: Boolean(caps.memory_resident) },
      { label: t('diag.cap_collectible_loader'), on: Boolean(caps.collectible_plugin_loader) },
      { label: t('diag.cap_non_blocking'), on: Boolean(caps.non_blocking_only) },
      { label: t('diag.cap_websocket'), on: Boolean(caps.websocket_upgrade) },
      { label: t('diag.cap_http2'), on: Boolean(caps.http2_supported) },
      { label: t('diag.cap_chunked'), on: Boolean(caps.downstream_chunked_streaming) },
      { label: t('diag.cap_outbound_http'), on: Boolean(caps.outbound_http) },
      { label: t('diag.cap_outbound_tcp'), on: Boolean(caps.outbound_tcp) },
      { label: t('diag.cap_dns'), on: Boolean(caps.dns_resolve) },
      { label: t('diag.cap_exec'), on: Boolean(caps.exec_subprocess) },
      { label: t('diag.cap_fs_read'), on: Boolean(caps.fs_read) },
      { label: t('diag.cap_temp_write'), on: Boolean(caps.fs_write_temp) },
    ];
  }, [caps, t]);

  const filteredModules = useMemo(() => {
    const mods = ext?.modules ?? [];
    const q = modFilter.trim().toLowerCase();
    if (!q) return mods;
    return mods.filter((m) => m.toLowerCase().includes(q));
  }, [ext?.modules, modFilter]);

  const hasExtensionData = Boolean(
    (ext?.db_drivers && ext.db_drivers.length > 0) ||
    (ext?.web_frameworks && ext.web_frameworks.length > 0) ||
    (ext?.disabled_functions && ext.disabled_functions.length > 0) ||
    (ext?.modules && ext.modules.length > 0)
  );

  if (!caps && !hasExtensionData) {
    return (
      <div className="pt-2">
        <EmptyState size="row" title={t('empty.diag_no_caps')} />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4 pt-2">
      {ext?.modules && ext.modules.length > 0 && (
        <div className="flex justify-end">
          <InputGroup className="w-48 sm:w-60">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              placeholder={t('diag.filter_modules')}
              value={modFilter}
              onChange={(e) => setModFilter(e.target.value)}
            />
          </InputGroup>
        </div>
      )}

      <div className="grid grid-cols-2 gap-x-6 gap-y-2 sm:grid-cols-3 lg:grid-cols-4">
        {capFlags.map((c) => (
          <div
            key={c.label}
            className={cn(
              'flex items-center gap-2 text-xs',
              c.on ? 'text-foreground' : 'text-muted-foreground/60'
            )}
          >
            <span
              className={cn(
                'size-1.5 shrink-0 rounded-full',
                c.on ? 'bg-status-ok' : 'bg-muted-foreground/30'
              )}
            />
            <span>{c.label}</span>
          </div>
        ))}
      </div>

      {(caps?.local_cache_store ||
        (caps?.crypto_native && caps.crypto_native.length > 0) ||
        (ext?.db_drivers && ext.db_drivers.length > 0) ||
        (ext?.web_frameworks && ext.web_frameworks.length > 0) ||
        (ext?.disabled_functions && ext.disabled_functions.length > 0)) && (
        <div className="flex flex-col gap-2 font-mono text-xs">
          {caps?.local_cache_store && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.cache_store')}</span>
              {caps.local_cache_store}
            </div>
          )}
          {caps?.crypto_native && caps.crypto_native.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.native_crypto')}</span>
              {caps.crypto_native.join(', ')}
            </div>
          )}
          {ext?.db_drivers && ext.db_drivers.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.db_drivers')}</span>
              {ext.db_drivers.join(', ')}
            </div>
          )}
          {ext?.web_frameworks && ext.web_frameworks.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.web_frameworks')}</span>
              {ext.web_frameworks.join(', ')}
            </div>
          )}
          {ext?.disabled_functions && ext.disabled_functions.length > 0 && (
            <div className="text-status-warn">
              <span className="font-sans">
                {t('diag.disabled_functions', { count: ext.disabled_functions.length })}
              </span>
              {(expandDisabledFns
                ? ext.disabled_functions
                : ext.disabled_functions.slice(0, 12)
              ).join(', ')}
              {ext.disabled_functions.length > 12 && (
                <button
                  type="button"
                  className="ml-2 font-sans text-[11px] text-primary hover:underline"
                  onClick={() => setExpandDisabledFns((v) => !v)}
                >
                  {expandDisabledFns
                    ? t('diag.show_less')
                    : t('diag.show_all_count', { count: ext.disabled_functions.length })}
                </button>
              )}
            </div>
          )}
        </div>
      )}

      {ext?.modules &&
        ext.modules.length > 0 &&
        (filteredModules.length > 0 ? (
          <ScrollArea
            className="max-h-48"
            viewportClassName="flex flex-wrap gap-x-4 gap-y-1 pt-1 pr-4 font-mono text-xs text-muted-foreground"
          >
            {filteredModules.map((m) => (
              <span key={m}>{m}</span>
            ))}
          </ScrollArea>
        ) : (
          <EmptyState
            size="row"
            announce
            title={t('empty.diag_no_match_modules', { query: modFilter.trim() })}
            actions={[
              { label: t('common.clear'), onClick: () => setModFilter(''), variant: 'link' },
            ]}
          />
        ))}
    </div>
  );
});

/* ==================== Snapshot Diff Helpers ==================== */
function flattenSnapshotForDiff(data: SysInfoSnapshotData): Record<string, string> {
  const out: Record<string, string> = { ...flattenRuntimeProperties(data) };
  if (data.host) {
    if (data.host.hostname) out['host.hostname'] = data.host.hostname;
    if (data.host.os_name) out['host.os_name'] = data.host.os_name;
    if (data.host.kernel_version) out['host.kernel_version'] = data.host.kernel_version;
    if (data.host.cpu_cores !== undefined) out['host.cpu_cores'] = String(data.host.cpu_cores);
    if (data.host.total_memory_bytes !== undefined)
      out['host.total_memory'] = formatBytes(data.host.total_memory_bytes);
  }
  if (data.process) {
    if (data.process.pid !== undefined) out['process.pid'] = String(data.process.pid);
    if (data.process.user) out['process.user'] = data.process.user;
    if (data.process.is_privileged !== undefined)
      out['process.is_privileged'] = String(data.process.is_privileged);
  }
  if (data.memory) {
    if (data.memory.model) out['memory.model'] = data.memory.model;
    if (data.memory.heap_used_bytes !== undefined)
      out['memory.heap_used'] = formatBytes(data.memory.heap_used_bytes);
    if (data.memory.heap_max_bytes !== undefined)
      out['memory.heap_max'] = formatBytes(data.memory.heap_max_bytes);
    if (data.memory.rss_bytes !== undefined) out['memory.rss'] = formatBytes(data.memory.rss_bytes);
  }
  if (data.filesystem) {
    if (data.filesystem.working_dir) out['fs.working_dir'] = data.filesystem.working_dir;
    if (data.filesystem.app_root) out['fs.app_root'] = data.filesystem.app_root;
    if (data.filesystem.temp_dir) out['fs.temp_dir'] = data.filesystem.temp_dir;
    if (data.filesystem.temp_writable !== undefined)
      out['fs.temp_writable'] = String(data.filesystem.temp_writable);
  }
  if (data.env) {
    for (const [k, v] of Object.entries(data.env)) {
      out[`env.${k}`] = v;
    }
  }
  if (data.extensions?.loaded_count !== undefined) {
    out['extensions.loaded_count'] = String(data.extensions.loaded_count);
  }
  return out;
}

/* ==================== Main DiagnosticsView ==================== */
export const DiagnosticsView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  onRefreshSites,
  onLatestSnapshotLoaded,
  onOpenPathInFiles,
}) => {
  const { t, locale } = useI18n();
  const [snapshots, setSnapshots] = useState<Snapshot[]>([]);
  const [snapshotBodies, setSnapshotBodies] = useState<Record<string, Snapshot>>({});
  const [historyLoading, setHistoryLoading] = useState(true);
  const [historyLoadedOnce, setHistoryLoadedOnce] = useState(false);
  const [historyError, setHistoryError] = useState<AppError | null>(null);
  const [loadingBody, setLoadingBody] = useState(false);
  const [bodyError, setBodyError] = useState<AppError | null>(null);
  const [collectError, setCollectError] = useState<AppError | null>(null);
  const [bodyRetryNonce, setBodyRetryNonce] = useState(0);
  const [compareBaseLoading, setCompareBaseLoading] = useState(false);
  const [compareBaseErrorRaw, setCompareBaseErrorRaw] = useState<unknown>(null);
  const [compareBaseRetryNonce, setCompareBaseRetryNonce] = useState(0);
  const [runs, setRuns] = useState<CollectionRun[]>([]);
  const [selectedRunId, setSelectedRunId] = useState<string>('');
  const [compareMode, setCompareMode] = useState(false);
  const [compareBaseRunId, setCompareBaseRunId] = useState<string>('');
  const [activeTab, setActiveTab] = useState<string>('props');
  const [busy, setBusy] = useState(false);
  const showCollectSpinner = useDelayedLoading(busy);

  const compareBaseError = useMemo(
    () => (compareBaseErrorRaw ? classifyError(compareBaseErrorRaw, locale) : null),
    [compareBaseErrorRaw, locale]
  );

  function retryCompareBase() {
    setCompareBaseRetryNonce((n) => n + 1);
  }

  const localeRef = useRef(locale);
  localeRef.current = locale;
  const historyLoadedOnceRef = useRef(historyLoadedOnce);
  historyLoadedOnceRef.current = historyLoadedOnce;

  const loadHistory = useCallback(async () => {
    if (!historyLoadedOnceRef.current) {
      setHistoryLoading(true);
    }
    try {
      const [snRes, runRes] = await Promise.all([
        api.listSnapshots(site.id),
        api.listRuns(site.id),
      ]);
      const list = snRes.snapshots || [];
      setSnapshots(list);
      setRuns(runRes.runs || []);
      setHistoryError(null);
      setHistoryLoadedOnce(true);
      if (list.length > 0) {
        setSelectedRunId((prev) => (list.some((s) => s.run_id === prev) ? prev : list[0].run_id));
        if (list.length > 1) {
          setCompareBaseRunId((prev) =>
            list.some((s) => s.run_id === prev) ? prev : list[1].run_id
          );
        }
      } else {
        setSelectedRunId('');
        setCompareBaseRunId('');
      }
    } catch (err) {
      setHistoryError(classifyError(err, localeRef.current));
    } finally {
      setHistoryLoading(false);
    }
  }, [site.id]);

  useEffect(() => {
    setSnapshotBodies({});
    setSelectedRunId('');
    setCompareMode(false);
    setCompareBaseRunId('');
    setHistoryLoadedOnce(false);
    setHistoryLoading(true);
    setHistoryError(null);
    setBodyError(null);
    setCompareBaseLoading(false);
    setCompareBaseErrorRaw(null);
    void loadHistory();
  }, [loadHistory]);

  // Lazy-load active snapshot body_json for selectedRunId.
  useEffect(() => {
    if (!selectedRunId) {
      setLoadingBody(false);
      setBodyError(null);
      return;
    }
    if (snapshotBodies[selectedRunId]) {
      setLoadingBody(false);
      setBodyError(null);
      return;
    }
    const fromList = snapshots.find((s) => s.run_id === selectedRunId);
    if (fromList?.body_json) {
      setSnapshotBodies((prev) => ({ ...prev, [selectedRunId]: fromList }));
      setLoadingBody(false);
      setBodyError(null);
      return;
    }

    let cancelled = false;
    setLoadingBody(true);
    setBodyError(null);
    api
      .getSnapshot(site.id, selectedRunId)
      .then((res) => {
        if (cancelled) return;
        if (res.snapshot?.run_id) {
          setSnapshotBodies((prev) => ({ ...prev, [res.snapshot.run_id]: res.snapshot }));
        }
        setBodyError(null);
      })
      .catch((err) => {
        if (!cancelled) setBodyError(classifyError(err, locale));
      })
      .finally(() => {
        if (!cancelled) setLoadingBody(false);
      });
    return () => {
      cancelled = true;
    };
  }, [site.id, selectedRunId, snapshots, snapshotBodies, bodyRetryNonce, locale]);

  // Lazy-load baseline snapshot body_json when comparing.
  useEffect(() => {
    if (!compareMode || !compareBaseRunId) {
      setCompareBaseLoading(false);
      setCompareBaseErrorRaw(null);
      return;
    }
    if (snapshotBodies[compareBaseRunId]) {
      setCompareBaseLoading(false);
      setCompareBaseErrorRaw(null);
      return;
    }
    const fromList = snapshots.find((s) => s.run_id === compareBaseRunId);
    if (fromList?.body_json) {
      setSnapshotBodies((prev) => ({ ...prev, [compareBaseRunId]: fromList }));
      setCompareBaseLoading(false);
      setCompareBaseErrorRaw(null);
      return;
    }

    let cancelled = false;
    setCompareBaseLoading(true);
    setCompareBaseErrorRaw(null);
    api
      .getSnapshot(site.id, compareBaseRunId)
      .then((res) => {
        if (cancelled) return;
        if (res.snapshot?.run_id) {
          setSnapshotBodies((prev) => ({ ...prev, [res.snapshot.run_id]: res.snapshot }));
        }
        setCompareBaseErrorRaw(null);
      })
      .catch((err) => {
        if (!cancelled) setCompareBaseErrorRaw(err);
      })
      .finally(() => {
        if (!cancelled) setCompareBaseLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [site.id, compareMode, compareBaseRunId, snapshots, snapshotBodies, compareBaseRetryNonce]);

  async function handleCollect() {
    setBusy(true);
    setCollectError(null);
    const progressToastId = pushProgressToast(t('diag.toast_collecting'));
    try {
      const res = await api.collectSnapshot(site.id);
      if (res.snapshot?.run_id) {
        setSnapshotBodies((prev) => ({ ...prev, [res.snapshot.run_id]: res.snapshot }));
      }
      const message = t('diag.toast_collected', { runId: res.snapshot.run_id });
      if (typeof document !== 'undefined' && document.hidden) {
        dismissToast(progressToastId);
        pushNotification({
          id: `diag-collect-${res.snapshot.run_id}`,
          title: t('diag.notif_collected_title'),
          body: message,
          tone: 'success',
        });
      } else {
        resolveToast(progressToastId, {
          message,
          tone: 'success',
          durationMs: 3500,
        });
      }
      await Promise.all([loadHistory(), onRefreshSites()]);
      setSelectedRunId(res.snapshot.run_id);
    } catch (err) {
      dismissToast(progressToastId);
      setCollectError(classifyError(err, locale));
      await Promise.all([loadHistory(), onRefreshSites()]);
    } finally {
      setBusy(false);
    }
  }

  const activeSnap = useMemo(() => {
    const meta = snapshots.find((s) => s.run_id === selectedRunId) || snapshots[0] || null;
    if (!meta) return null;
    return snapshotBodies[meta.run_id] || meta;
  }, [snapshots, snapshotBodies, selectedRunId]);

  const parsedBody = useMemo<SysInfoSnapshotData | null>(() => {
    if (!activeSnap?.body_json) return null;
    try {
      return JSON.parse(activeSnap.body_json) as SysInfoSnapshotData;
    } catch {
      return null;
    }
  }, [activeSnap]);

  useEffect(() => {
    if (onLatestSnapshotLoaded && parsedBody) {
      onLatestSnapshotLoaded(parsedBody);
    }
  }, [onLatestSnapshotLoaded, parsedBody]);

  const compareBaseBody = useMemo<SysInfoSnapshotData | null>(() => {
    if (!compareMode || !compareBaseRunId) return null;
    const baseSnap = snapshotBodies[compareBaseRunId];
    if (!baseSnap?.body_json) return null;
    try {
      return JSON.parse(baseSnap.body_json) as SysInfoSnapshotData;
    } catch {
      return null;
    }
  }, [compareMode, compareBaseRunId, snapshotBodies]);

  const snapshotDiffRows = useMemo(() => {
    if (!compareMode || !parsedBody || !compareBaseBody) return [];
    const baseMap = flattenSnapshotForDiff(compareBaseBody);
    const currMap = flattenSnapshotForDiff(parsedBody);
    const keys = Array.from(new Set([...Object.keys(baseMap), ...Object.keys(currMap)])).sort();
    const diffs: Array<{
      key: string;
      before?: string;
      after?: string;
      kind: 'added' | 'removed' | 'changed';
    }> = [];
    for (const k of keys) {
      if (k === 'meta.sample_id' || k === 'meta.probe_duration_ms') continue;
      const b = baseMap[k];
      const a = currMap[k];
      if (b === a) continue;
      if (b === undefined) diffs.push({ key: k, after: a, kind: 'added' });
      else if (a === undefined) diffs.push({ key: k, before: b, kind: 'removed' });
      else diffs.push({ key: k, before: b, after: a, kind: 'changed' });
    }
    return diffs;
  }, [compareMode, parsedBody, compareBaseBody]);

  const envRecord = useMemo<Record<string, string>>(() => {
    if (!parsedBody?.env) return {};
    return Object.fromEntries(
      Object.entries(parsedBody.env)
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([k, v]) => [k, v])
    );
  }, [parsedBody]);

  const runtimeProps = useMemo<Record<string, string>>(
    () => (parsedBody ? flattenRuntimeProperties(parsedBody) : {}),
    [parsedBody]
  );

  const prettyRawJson = useMemo(
    () => (parsedBody ? JSON.stringify(parsedBody, null, 2) : activeSnap?.body_json || ''),
    [parsedBody, activeSnap]
  );

  const summaryByteLength = useMemo(
    () => (activeSnap ? new Blob([activeSnap.summary_text]).size : 0),
    [activeSnap]
  );

  const latestRun = runs[0] || null;
  const latestRunError = useMemo(() => {
    if (!latestRun?.error_code && !latestRun?.error_detail) return null;
    return classifyError({ code: latestRun.error_code, message: latestRun.error_detail }, locale);
  }, [latestRun?.error_code, latestRun?.error_detail, locale]);

  function formatRunStatus(status: CollectionRun['status']): string {
    switch (status) {
      case 'succeeded':
        return t('diag.status_succeeded');
      case 'running':
        return t('diag.status_running');
      case 'failed':
        return t('diag.status_failed');
      case 'interrupted':
        return t('diag.status_interrupted');
      default:
        return status;
    }
  }
  const archived = Boolean(site.archived_at);
  const isOffline = offlineCachedMode || site.status === 'offline';
  const canCollect = !archived && !isOffline && Boolean(site.endpoint) && site.credential_bound;

  async function handleCopySummary() {
    if (!activeSnap) return;
    if (await copyText(activeSnap.summary_text)) {
      pushToast(t('diag.toast_copied_summary', { bytes: summaryByteLength }), 'success');
    }
  }

  async function handleCopyRawJson() {
    if (!prettyRawJson) return;
    if (await copyText(prettyRawJson)) {
      pushToast(t('diag.toast_copied_json'), 'success');
    }
  }

  function handleExportSnapshotJson() {
    if (!activeSnap || !prettyRawJson) return;
    const blob = new Blob([prettyRawJson], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    const safeName = site.name.replace(/[^a-zA-Z0-9._-]+/g, '_');
    const filename = `${safeName}-${activeSnap.run_id}.json`;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
    pushToast(t('diag.toast_exported', { filename }), 'success');
  }

  const rootRef = useRef<HTMLDivElement | null>(null);
  const pageScrollRegistry = usePageScrollRegistry();

  useEffect(() => {
    if (!pageScrollRegistry) return;
    const root = rootRef.current;
    if (!root) {
      pageScrollRegistry.setLandmarks([]);
      return;
    }

    const collect = () => {
      const headings = Array.from(root.querySelectorAll<HTMLElement>('h2'));
      if (headings.length === 0) {
        pageScrollRegistry.setLandmarks([]);
        return;
      }
      const docEl = document.scrollingElement ?? document.documentElement;
      const totalHeight = Math.max(1, docEl.scrollHeight);
      const zoom = getEffectiveCssZoom();
      const items: ScrollLandmark[] = headings.map((heading, idx) => {
        const rect = heading.getBoundingClientRect();
        const absTop = rect.top / zoom + docEl.scrollTop;
        const section = heading.closest('section') ?? heading.parentElement;
        const title = (heading.textContent ?? '').trim();
        let preview = '';
        if (section) {
          const rawSectionText = (section.textContent ?? '').replace(/\s+/g, ' ').trim();
          const bodyText = rawSectionText.startsWith(title)
            ? rawSectionText.slice(title.length).trim()
            : rawSectionText;
          preview = extractSentencePreview(bodyText, 40, 140);
        }
        return {
          id: `diag-section-${idx}`,
          ratio: absTop / totalHeight,
          topPx: absTop,
          title,
          preview,
          onSelect: () => {
            scrollDocumentToElement(heading, 72);
          },
        };
      });
      pageScrollRegistry.setLandmarks(items);
    };

    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(root);
    }
    window.addEventListener('resize', collect, { passive: true });
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
      window.removeEventListener('resize', collect);
      pageScrollRegistry.setLandmarks([]);
    };
  }, [pageScrollRegistry, activeSnap?.run_id, activeTab, compareMode, parsedBody]);

  return (
    <div ref={rootRef} className="flex flex-col gap-6" data-testid="diagnostics-view">
      {archived && (
        <Alert>
          <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} />
          <AlertDescription>{t('diag.archived_notice')}</AlertDescription>
        </Alert>
      )}

      {/* Top Control & Status Strip */}
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-3">
            {snapshots.length > 0 && (
              <NativeSelect
                size="sm"
                className="w-96 max-w-full font-mono"
                data-testid="snapshot-history-select"
                value={activeSnap?.run_id || ''}
                onChange={(e) => setSelectedRunId(e.target.value)}
                aria-label={t('diag.select_snapshot_aria')}
              >
                {snapshots.map((sn, idx) => (
                  <NativeSelectOption key={sn.run_id} value={sn.run_id}>
                    #{snapshots.length - idx} · {formatTimestamp(sn.received_at)} ({sn.run_id})
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {snapshots.length >= 2 && (
              <Button
                variant={compareMode ? 'default' : 'outline'}
                size="sm"
                data-testid="diag-compare-btn"
                onClick={() => setCompareMode((v) => !v)}
              >
                {compareMode ? t('diag.exit_compare') : t('diag.compare')}
              </Button>
            )}
            {activeSnap && parsedBody && (
              <Button
                variant="outline"
                size="sm"
                data-testid="diag-export-json-btn"
                onClick={handleExportSnapshotJson}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('diag.export_json')}
              </Button>
            )}
            <Button variant="ghost" size="sm" onClick={loadHistory} disabled={busy}>
              {t('common.refresh')}
            </Button>
            <DisabledTooltipWrapper
              reason={isOffline ? t('diag.collect_offline_tooltip') : undefined}
            >
              <Button
                size="sm"
                data-testid="collect-snapshot-btn"
                onClick={handleCollect}
                disabled={busy || !canCollect}
              >
                {showCollectSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {showCollectSpinner ? t('diag.collecting') : t('diag.collect')}
              </Button>
            </DisabledTooltipWrapper>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-x-8 gap-y-2 text-xs lg:grid-cols-2">
          <div className="flex flex-wrap items-baseline gap-2" data-testid="latest-attempt-card">
            <span className="text-muted-foreground">{t('diag.latest_attempt')}</span>
            {latestRun ? (
              <>
                <span
                  className={cn(
                    'font-medium',
                    latestRun.status === 'succeeded'
                      ? 'text-status-ok'
                      : latestRun.status === 'running'
                        ? 'text-foreground'
                        : 'text-destructive'
                  )}
                  data-testid="latest-run-status"
                >
                  {formatRunStatus(latestRun.status)}
                </span>
                <span className="font-mono text-muted-foreground">{latestRun.id}</span>
                <span className="tabular-nums text-muted-foreground">
                  {formatTimestamp(latestRun.started_at)}
                </span>
                {latestRunError && (
                  <TooltipLabel
                    content={latestRunError.technicalDetail || undefined}
                    touchBehavior="tap"
                  >
                    <span
                      tabIndex={latestRunError.technicalDetail ? 0 : undefined}
                      className="rounded-sm break-words text-destructive outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      data-testid="latest-run-error"
                    >
                      {latestRunError.nextStep
                        ? t('common.title_next_step', {
                            title: latestRunError.title,
                            nextStep: latestRunError.nextStep,
                          })
                        : latestRunError.title}
                    </span>
                  </TooltipLabel>
                )}
              </>
            ) : historyLoading && !historyLoadedOnce ? (
              <Skeleton className="h-4 w-24" />
            ) : (
              <span className="text-muted-foreground">{t('empty.diag_not_collected')}</span>
            )}
          </div>

          <div className="flex flex-wrap items-baseline gap-2" data-testid="latest-succeeded-card">
            <span className="text-muted-foreground">{t('diag.latest_snapshot')}</span>
            {snapshots.length > 0 ? (
              <>
                <span className="font-medium text-status-ok">
                  {t('diag.saved_count', { count: snapshots.length })}
                </span>
                <span className="font-mono text-muted-foreground" data-testid="latest-snapshot-id">
                  {snapshots[0].run_id}
                </span>
                <span className="tabular-nums text-muted-foreground">
                  {formatTimestamp(snapshots[0].received_at)} · {snapshots[0].runtime}
                </span>
              </>
            ) : historyLoading && !historyLoadedOnce ? (
              <Skeleton className="h-4 w-24" />
            ) : (
              <span className="text-muted-foreground">{t('empty.diag_not_collected')}</span>
            )}
          </div>
        </div>
      </div>

      {(collectError || (latestRun?.status === 'failed' && latestRunError)) && (
        <div className="flex flex-col gap-2" data-testid="diag-collect-error">
          <ErrorFeedbackPanel error={(collectError || latestRunError)!} compact />
          <div className="flex justify-end gap-2">
            {collectError && (
              <Button type="button" size="xs" variant="ghost" onClick={() => setCollectError(null)}>
                {t('common.close')}
              </Button>
            )}
            {canCollect && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={busy}
                onClick={() => void handleCollect()}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('common.retry')}
              </Button>
            )}
          </div>
        </div>
      )}

      {historyError && snapshots.length > 0 && (
        <div className="flex flex-col gap-2" data-testid="diag-history-inline-error">
          <ErrorFeedbackPanel error={historyError} />
          <div className="flex justify-end">
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={historyLoading}
              onClick={() => void loadHistory()}
            >
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('common.retry')}
            </Button>
          </div>
        </div>
      )}

      {(() => {
        if (historyLoading && !historyLoadedOnce) {
          return (
            <div className="flex flex-col gap-4" data-testid="diag-history-loading">
              <Skeleton className="h-28 w-full" />
              <div className="grid grid-cols-1 gap-6 xl:grid-cols-3">
                <Skeleton className="h-40 w-full" />
                <Skeleton className="h-40 w-full" />
                <Skeleton className="h-40 w-full" />
              </div>
            </div>
          );
        }
        if (historyError && snapshots.length === 0) {
          return (
            <FailedState
              size="page"
              error={historyError}
              title={t('empty.diag_history_failed')}
              reassurance={t('empty.diag_safe')}
              onRetry={() => void loadHistory()}
              retrying={historyLoading}
              data-testid="diag-history-error"
              retryTestId="diag-history-retry-btn"
            />
          );
        }
        if (!activeSnap) {
          return (
            <EmptyState
              size="page"
              data-testid="no-snapshot-hint"
              picture={<DiagnosticsWireframe accent={canCollect} locked={false} />}
              title={t('diag.no_snapshots')}
              description={
                canCollect
                  ? t('empty.diag_collect_desc')
                  : archived
                    ? t('empty.diag_archived_desc')
                    : t('empty.diag_offline_desc')
              }
              actions={
                canCollect
                  ? [
                      {
                        label: t('diag.collect'),
                        onClick: () => void handleCollect(),
                        variant: 'primary',
                        busy,
                      },
                    ]
                  : undefined
              }
            />
          );
        }
        if (bodyError && !parsedBody) {
          return (
            <FailedState
              size="page"
              error={bodyError}
              title={t('empty.diag_body_failed')}
              reassurance={t('empty.diag_safe')}
              onRetry={() => setBodyRetryNonce((n) => n + 1)}
              retrying={loadingBody}
              data-testid="diag-body-error"
              retryTestId="diag-body-retry-btn"
            />
          );
        }
        const bodyPendingLoad = !activeSnap.body_json && !snapshotBodies[activeSnap.run_id];
        if ((loadingBody || bodyPendingLoad) && !parsedBody) {
          return (
            <div className="flex flex-col gap-4" data-testid="snapshot-loading">
              <Skeleton className="h-28 w-full" />
              <div className="grid grid-cols-1 gap-6 xl:grid-cols-3">
                <Skeleton className="h-40 w-full" />
                <Skeleton className="h-40 w-full" />
                <Skeleton className="h-40 w-full" />
              </div>
            </div>
          );
        }
        if (!parsedBody) {
          const latestOtherSnap = snapshots.find((s) => s.run_id !== activeSnap.run_id) ?? null;
          return (
            <EmptyState
              size="page"
              icon={{ name: 'alert', tone: 'accent' }}
              title={t('empty.diag_unreadable')}
              description={t('empty.diag_unreadable_desc')}
              actions={
                latestOtherSnap
                  ? [
                      {
                        label: t('empty.diag_view_latest'),
                        onClick: () => setSelectedRunId(latestOtherSnap.run_id),
                        variant: 'ghost',
                      },
                    ]
                  : undefined
              }
            />
          );
        }
        const compareBaseLoaded = Boolean(
          compareBaseRunId &&
          (snapshotBodies[compareBaseRunId] ||
            snapshots.find((s) => s.run_id === compareBaseRunId)?.body_json)
        );
        return (
          <div className="flex flex-col gap-8" data-testid="snapshot-detail-panel">
            {/* Snapshot Diff */}
            {compareMode && snapshots.length >= 2 && (
              <section className="flex flex-col gap-3" data-testid="diag-diff-panel">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="font-heading text-sm font-semibold text-foreground">
                      {t('diag.diff_title')}
                    </h2>
                    <label htmlFor="diag-baseline-select" className="text-xs text-muted-foreground">
                      {t('diag.diff_col_baseline')}
                    </label>
                    <NativeSelect
                      id="diag-baseline-select"
                      size="sm"
                      className="w-80 max-w-full font-mono"
                      value={compareBaseRunId}
                      onChange={(e) => setCompareBaseRunId(e.target.value)}
                      aria-label={t('diag.baseline_snapshot_aria')}
                    >
                      {snapshots
                        .map((sn, idx) => ({ sn, seq: snapshots.length - idx }))
                        .filter(({ sn }) => sn.run_id !== activeSnap.run_id)
                        .map(({ sn, seq }) => (
                          <NativeSelectOption key={sn.run_id} value={sn.run_id}>
                            #{seq} · {formatTimestamp(sn.received_at)} ({sn.run_id})
                          </NativeSelectOption>
                        ))}
                    </NativeSelect>
                    <span className="font-mono text-xs text-muted-foreground">
                      → {activeSnap.run_id}
                    </span>
                  </div>
                  <span className="font-mono text-xs tabular-nums text-muted-foreground">
                    {t('diag.diff_changes', { count: snapshotDiffRows.length })}
                  </span>
                </div>

                {compareBaseError ? (
                  <FailedState
                    size="row"
                    error={compareBaseError}
                    title={t('empty.diag_baseline_failed')}
                    onRetry={retryCompareBase}
                    retrying={compareBaseLoading}
                  />
                ) : compareBaseLoading || !compareBaseLoaded ? (
                  <div className="py-4 text-xs text-muted-foreground">{t('diag.diff_loading')}</div>
                ) : !compareBaseBody ? (
                  <EmptyState size="row" title={t('empty.diag_unreadable')} />
                ) : snapshotDiffRows.length === 0 ? (
                  <EmptyState size="row" title={t('diag.diff_none')} />
                ) : (
                  <ScrollArea orientation="both" className="max-h-64" viewportClassName="pr-4 pb-4">
                    <Table containerClassName="overflow-visible">
                      <TableHeader>
                        <TableRow className="hover:bg-transparent">
                          <TableHead className="pl-2">{t('diag.diff_col_field')}</TableHead>
                          <TableHead>{t('diag.diff_col_baseline')}</TableHead>
                          <TableHead className="pr-2">{t('diag.diff_col_current')}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {snapshotDiffRows.map((row) => (
                          <TableRow key={row.key}>
                            <TableCell className="pl-2 font-mono text-xs font-medium">
                              {row.key}
                            </TableCell>
                            <TableCell className="font-mono text-xs wrap-anywhere text-destructive">
                              {row.before ?? t('diag.diff_val_none')}
                            </TableCell>
                            <TableCell className="pr-2 font-mono text-xs wrap-anywhere text-status-ok">
                              {row.after ?? t('diag.diff_val_removed')}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </ScrollArea>
                )}
              </section>
            )}

            {/* Operating System */}
            <OsWidget data={parsedBody} />

            {/* Process & Runtime */}
            <ProcessWidget data={parsedBody} onOpenPathInFiles={onOpenPathInFiles} />

            {/* Memory, Network, File Systems */}
            <div className="grid grid-cols-1 gap-8 xl:grid-cols-3">
              <MemoryWidget data={parsedBody} />
              <NetworkWidget data={parsedBody} />
              <FileSystemWidget data={parsedBody} onOpenPathInFiles={onOpenPathInFiles} />
            </div>

            {/* Searchable Tables */}
            <Tabs value={activeTab} onValueChange={setActiveTab}>
              <TabsList aria-label={t('diag.details_tabs_aria')}>
                <TabsTrigger value="props" data-testid="diag-tab-props">
                  {t('diag.tab_props')}
                  <span className="ml-1 font-mono text-[10px] tabular-nums opacity-70">
                    {Object.keys(runtimeProps).length}
                  </span>
                </TabsTrigger>
                <TabsTrigger value="env" data-testid="diag-tab-env">
                  {t('diag.tab_env')}
                  <span className="ml-1 font-mono text-[10px] tabular-nums opacity-70">
                    {Object.keys(envRecord).length}
                  </span>
                </TabsTrigger>
                <TabsTrigger value="caps" data-testid="diag-tab-caps">
                  {t('diag.tab_caps')}
                  {(parsedBody.extensions?.loaded_count ?? 0) > 0 && (
                    <span className="ml-1 font-mono text-[10px] tabular-nums opacity-70">
                      {parsedBody.extensions?.loaded_count}
                    </span>
                  )}
                </TabsTrigger>
                <TabsTrigger value="raw" data-testid="diag-tab-raw">
                  {t('diag.tab_raw')}
                </TabsTrigger>
              </TabsList>

              <TabsContent value="props">
                <KeyValueList
                  data={runtimeProps}
                  emptyText={t('diag.empty_props')}
                  noMatchKey="empty.kv_no_match_props"
                />
              </TabsContent>

              <TabsContent value="env">
                <KeyValueList
                  data={envRecord}
                  emptyText={t('diag.empty_env')}
                  noMatchKey="empty.kv_no_match_env"
                  testId="snap-env-tags"
                />
              </TabsContent>

              <TabsContent value="caps">
                <CapabilitiesAndExtensionsPanel data={parsedBody} />
              </TabsContent>

              <TabsContent value="raw">
                <div className="flex flex-col gap-3 pt-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {t('diag.schema_label', { version: activeSnap.schema_version })}
                    </span>
                    <Button size="xs" variant="ghost" onClick={handleCopyRawJson}>
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('diag.copy_json')}
                    </Button>
                  </div>
                  <ScrollArea
                    as="pre"
                    orientation="both"
                    className="max-h-96 rounded-md bg-muted/35"
                    viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground"
                    padContent={false}
                  >
                    {prettyRawJson}
                  </ScrollArea>
                </div>
              </TabsContent>
            </Tabs>

            {/* AI Compact Summary */}
            <section className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-baseline gap-3">
                  <h2 className="font-heading text-sm font-semibold text-foreground">
                    {t('diag.ai_summary')}
                  </h2>
                  <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                    {summaryByteLength} / 2048 B · {activeSnap.run_id}
                  </span>
                  <span className="text-[11px] text-muted-foreground">
                    {t('diag.ai_summary_hint')}
                  </span>
                </div>
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="copy-ai-summary-btn"
                  disabled={!activeSnap.summary_text?.trim()}
                  onClick={handleCopySummary}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.copy')}
                </Button>
              </div>
              {activeSnap.summary_text?.trim() ? (
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className="max-h-56 rounded-md bg-muted/35"
                  viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed whitespace-pre-wrap wrap-anywhere text-foreground"
                  viewportProps={{ 'data-testid': 'ai-summary-box' }}
                  padContent={false}
                >
                  {activeSnap.summary_text}
                </ScrollArea>
              ) : (
                <div className="rounded-md bg-muted/35" data-testid="ai-summary-box">
                  <EmptyState size="row" title={t('empty.diag_no_summary')} />
                </div>
              )}
            </section>
          </div>
        );
      })()}
    </div>
  );
};
