import React, { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Cancel01Icon,
  Copy01Icon,
  Download01Icon,
  Folder01Icon,
  InformationCircleIcon,
  MinusSignIcon,
  RefreshIcon,
  Search01Icon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import {
  computeSnapshotDiff,
  flattenRuntimeProperties,
  formatBytes,
  formatDurationMs,
  formatMemoryModel,
  formatRelativeTime,
  formatTimestamp,
  formatTimestampWithZone,
  formatUptimeSeconds,
  getUsageThresholdLevel,
  reconcileCompareBaseRunId,
  type SysInfoSnapshotData,
} from '@/components/diagnostics/formatters';
import { KeyValueList } from '@/components/diagnostics/KeyValueList';
import { LinuxAuditPanel } from '@/components/diagnostics/LinuxAuditPanel';
import { MemoryCharts, type DonutMetric } from '@/components/diagnostics/MemoryCharts';
import { RawJsonPanel } from '@/components/diagnostics/RawJsonPanel';
import { SnapshotDiffPanel } from '@/components/diagnostics/SnapshotDiffPanel';
import { TriageStrip } from '@/components/diagnostics/TriageStrip';
import { EmptyState } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { Kbd, KbdGroup } from '@/components/ui/kbd';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { pushNotification } from '@/components/ui/notifications';
import { usePageScrollActions } from '@/components/ui/page-scroll-context';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import {
  ScrollArea,
  scrollDocumentToElement,
  type ScrollLandmark,
} from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { dismissToast, pushProgressToast, pushToast, resolveToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useOnTabActiveChange, useTabActiveRef } from '@/hooks/useTabActive';
import { copyText } from '@/lib/clipboard';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { saveFileWithPicker } from '@/lib/saveFile';
import { extractSentencePreview, getEffectiveCssZoom } from '@/lib/scrollManager';
import { formatWindowsOsDisplayName } from '@/lib/windowsVersion';
import type {
  CollectionRun,
  DiagnosticsDetailTab,
  Site,
  SiteDiagnosticsPreferences,
  Snapshot,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteDiagnosticsPreferences;
  onUpdatePreferences?: (patch: SiteDiagnosticsPreferences) => void;
  onRefreshSites: () => Promise<void>;
  onLatestSnapshotLoaded?: (data: SysInfoSnapshotData | null) => void;
  onOpenPathInFiles?: (path: string) => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

function thresholdColor(pct: number, defaultToken: string): string {
  const level = getUsageThresholdLevel(pct);
  if (level === 'danger') return 'var(--destructive)';
  if (level === 'warn') return 'var(--status-warn)';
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

async function copyWithToast(text: string, successMessage: string, failMessage: string) {
  const ok = await copyText(text);
  if (ok) {
    pushToast(successMessage, 'success');
  } else {
    pushToast(failMessage, 'error');
  }
}

function parentDirOf(path: string): string {
  if (path.includes('/')) return path.slice(0, path.lastIndexOf('/')) || '/';
  if (path.includes('\\')) return path.slice(0, path.lastIndexOf('\\')) || path;
  return path;
}

function isEditableEventTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return target.isContentEditable;
}

/* ==================== Shared PathField ==================== */
interface PathFieldProps {
  label: string;
  path?: string;
  badge?: React.ReactNode;
  copySuccessMessage: string;
  onOpenPathInFiles?: (path: string) => void;
  openParentDir?: boolean;
  offlineCachedMode?: boolean;
  className?: string;
}

const PathField = memo(function PathField({
  label,
  path,
  badge,
  copySuccessMessage,
  onOpenPathInFiles,
  openParentDir = false,
  offlineCachedMode = false,
  className,
}: PathFieldProps) {
  const { t } = useI18n();
  const openTooltip = offlineCachedMode
    ? t('diag.open_in_files_cached')
    : openParentDir
      ? t('diag.open_parent_in_files')
      : t('diag.open_in_files');

  return (
    <div className={cn('min-w-0', className)}>
      <div className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
        <span>{label}</span>
        {badge}
        {path && (
          <div className="inline-flex items-center gap-1">
            <TooltipLabel content={t('diag.copy_path')}>
              <button
                type="button"
                aria-label={`${t('diag.copy_path')}: ${label}`}
                className="inline-flex size-6 items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                onClick={() =>
                  void copyWithToast(path, copySuccessMessage, t('common.copy_failed'))
                }
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
              </button>
            </TooltipLabel>
            {onOpenPathInFiles && (
              <TooltipLabel content={openTooltip}>
                <button
                  type="button"
                  className="inline-flex h-6 items-center gap-1 rounded-sm px-2 text-xs font-medium text-primary transition-colors hover:bg-muted hover:underline focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                  onClick={() => onOpenPathInFiles(openParentDir ? parentDirOf(path) : path)}
                >
                  <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-4" />
                  {t('diag.files_btn')}
                </button>
              </TooltipLabel>
            )}
          </div>
        )}
      </div>
      <div className="font-mono text-xs wrap-anywhere text-foreground select-text">
        {fmtText(path, t)}
      </div>
    </div>
  );
});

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
  const rawOsName = fmtText(host.os_name, t).trim() || '-';
  const windowsOsName = formatWindowsOsDisplayName(host);
  const osName = windowsOsName ?? rawOsName;
  const osNameTooltip =
    windowsOsName && rawOsName !== '-' && rawOsName !== windowsOsName
      ? `${windowsOsName} · ${rawOsName}`
      : undefined;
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
              {formatDurationMs(meta.probe_duration_ms)}
            </span>
          )}
        </div>
      </div>

      <TooltipGroup
        side="top"
        sideOffset={4}
        className="grid grid-cols-1 gap-x-6 gap-y-3 @xl:grid-cols-2 @4xl:grid-cols-4"
      >
        <div className="min-w-0">
          <div className="text-2xs text-muted-foreground">{t('diag.hostname')}</div>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground select-text"
            content={hostname !== '-' ? hostname : undefined}
          >
            {hostname}
          </TruncatedTooltip>
        </div>
        <div className="min-w-0">
          <div className="text-2xs text-muted-foreground">{t('diag.platform')}</div>
          <div className="truncate text-sm font-medium text-foreground">{platform}</div>
        </div>
        <div className="min-w-0">
          <div className="text-2xs text-muted-foreground">{t('diag.os_name')}</div>
          <TooltipLabel content={osNameTooltip}>
            <div className="min-w-0 truncate text-sm font-medium text-foreground">{osName}</div>
          </TooltipLabel>
        </div>
        <div className="min-w-0">
          <div className="text-2xs text-muted-foreground">{t('diag.architecture')}</div>
          <div className="truncate text-sm font-medium text-foreground">{archText}</div>
        </div>
      </TooltipGroup>

      <TooltipGroup
        side="top"
        sideOffset={4}
        className="grid grid-cols-1 gap-x-6 gap-y-2 pt-1 @xl:grid-cols-2 @4xl:grid-cols-4"
      >
        {extraSpecs.map((item) => (
          <div key={item.label} className="min-w-0">
            <div className="text-2xs text-muted-foreground">{item.label}</div>
            <TruncatedTooltip
              as="div"
              className={cn(
                'text-xs text-foreground select-text',
                item.mono && 'font-mono tabular-nums'
              )}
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
  offlineCachedMode,
  onOpenPathInFiles,
}: {
  data: SysInfoSnapshotData;
  offlineCachedMode: boolean;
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
    <section className="flex flex-col gap-3 border-t border-border/60 pt-6">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('diag.process_runtime')}</ZhHeadingText>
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

      <PropertyList className="@xl:grid-cols-2 @4xl:grid-cols-4">
        <PropertyItem label={t('diag.runtime')} stacked>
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
              className="text-xs text-muted-foreground"
              content={rt.implementation}
            >
              {rt.implementation}
            </TruncatedTooltip>
          )}
        </PropertyItem>

        <PropertyItem label={t('diag.user')} stacked>
          <TruncatedTooltip
            as="div"
            className="text-sm font-medium text-foreground"
            content={userDisplay}
          >
            {userDisplay}
          </TruncatedTooltip>
          {proc.group && <div className="truncate text-xs text-muted-foreground">{proc.group}</div>}
        </PropertyItem>

        <PropertyItem label={t('diag.pid')} stacked>
          <div className="font-mono text-sm font-semibold tabular-nums text-foreground">
            {pidDisplay}
          </div>
          {(proc.ppid !== undefined || proc.thread_count !== undefined) && (
            <div className="truncate font-mono text-xs tabular-nums text-muted-foreground">
              {proc.ppid !== undefined ? `PPID ${proc.ppid}` : ''}
              {proc.ppid !== undefined && proc.thread_count !== undefined ? ' · ' : ''}
              {proc.thread_count !== undefined
                ? t('diag.threads_count', { count: proc.thread_count })
                : ''}
            </div>
          )}
        </PropertyItem>

        <PropertyItem
          label={proc.uptime_sec !== undefined ? t('diag.uptime') : t('diag.execution_limit')}
          stacked
        >
          <div className="truncate text-sm font-medium text-foreground">{uptimeDisplay}</div>
          {proc.cpu_time_ms !== undefined && (
            <div className="truncate font-mono text-xs tabular-nums text-muted-foreground">
              CPU {formatDurationMs(proc.cpu_time_ms)}
            </div>
          )}
        </PropertyItem>
      </PropertyList>

      <div className="grid grid-cols-1 gap-x-6 gap-y-3 pt-1 @2xl:grid-cols-2">
        <PathField
          label={t('diag.working_dir')}
          path={fs.working_dir}
          copySuccessMessage={t('diag.toast_copied_cwd')}
          onOpenPathInFiles={onOpenPathInFiles}
          offlineCachedMode={offlineCachedMode}
        />

        <PathField
          label={t('diag.temp_dir')}
          path={fs.temp_dir}
          badge={
            fs.temp_writable !== undefined ? (
              <span
                className={cn(
                  'font-medium',
                  fs.temp_writable ? 'text-status-ok' : 'text-status-warn'
                )}
              >
                {fs.temp_writable ? t('diag.writable') : t('diag.readonly')}
              </span>
            ) : null
          }
          copySuccessMessage={t('diag.toast_copied_path')}
          onOpenPathInFiles={onOpenPathInFiles}
          offlineCachedMode={offlineCachedMode}
        />

        <PathField
          label={t('diag.app_root')}
          path={fs.app_root}
          copySuccessMessage={t('diag.toast_copied_app_root')}
          onOpenPathInFiles={onOpenPathInFiles}
          offlineCachedMode={offlineCachedMode}
        />

        <div className="min-w-0">
          <div className="text-2xs text-muted-foreground">{t('diag.staging_fingerprint')}</div>
          <PropertyList className="mt-1">
            <PropertyItem label={t('diag.field_load_mode')} valueClassName="font-mono text-2xs">
              {fmtText(caps.staging_mode, t)}
            </PropertyItem>
            <PropertyItem
              label={t('diag.field_cap_hash')}
              valueClassName="font-mono text-2xs break-all select-text"
            >
              {fmtText(caps.capabilities_hash, t)}
            </PropertyItem>
            {identity.instance_fingerprint && (
              <PropertyItem
                label={t('diag.field_instance_fp')}
                stacked
                valueClassName="font-mono text-2xs break-all select-text"
              >
                {identity.instance_fingerprint}
              </PropertyItem>
            )}
          </PropertyList>
        </div>

        {jvmArgs && jvmArgs.length > 0 && (
          <div className="min-w-0 @2xl:col-span-2">
            <div className="flex items-center gap-2 text-2xs text-muted-foreground">
              <span>{t('diag.jvm_args')}</span>
              <TooltipLabel content={t('diag.copy_jvm_args')}>
                <button
                  type="button"
                  aria-label={t('diag.copy_jvm_args')}
                  className="inline-flex size-6 items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                  onClick={() =>
                    void copyWithToast(
                      jvmArgs.join(' '),
                      t('diag.toast_copied_jvm_args'),
                      t('common.copy_failed')
                    )
                  }
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                </button>
              </TooltipLabel>
            </div>
            <div className="mt-1 flex flex-wrap gap-x-2 gap-y-1 font-mono text-xs leading-relaxed text-foreground select-text">
              {jvmArgs.map((arg, idx) => (
                <code key={`${idx}-${arg}`} className="break-all">
                  {arg}
                </code>
              ))}
            </div>
          </div>
        )}

        {configPaths && configPaths.length > 0 && (
          <div className="min-w-0 @2xl:col-span-2">
            <div className="text-2xs text-muted-foreground">{t('diag.config_paths')}</div>
            <div className="mt-1 flex flex-col gap-1">
              {configPaths.map((cfgPath) => (
                <div key={cfgPath} className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-xs wrap-anywhere text-foreground select-text">
                    {cfgPath}
                  </span>
                  <TooltipLabel content={t('diag.copy_path')}>
                    <button
                      type="button"
                      aria-label={`${t('diag.copy_path')}: ${cfgPath}`}
                      className="inline-flex size-6 items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                      onClick={() =>
                        void copyWithToast(
                          cfgPath,
                          t('diag.toast_copied_path'),
                          t('common.copy_failed')
                        )
                      }
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </button>
                  </TooltipLabel>
                  {onOpenPathInFiles && (
                    <TooltipLabel
                      content={
                        offlineCachedMode
                          ? t('diag.open_in_files_cached')
                          : t('diag.open_parent_in_files')
                      }
                    >
                      <button
                        type="button"
                        className="inline-flex h-6 items-center gap-1 rounded-sm px-2 text-xs font-medium text-primary transition-colors hover:bg-muted hover:underline focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                        onClick={() => onOpenPathInFiles(parentDirOf(cfgPath))}
                      >
                        <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-4" />
                        {t('diag.files_btn')}
                      </button>
                    </TooltipLabel>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}

        {fs.open_basedir && (
          <div className="min-w-0 @2xl:col-span-2">
            <div className="text-2xs text-muted-foreground">{t('diag.php_open_basedir')}</div>
            <div className="font-mono text-xs wrap-anywhere text-foreground select-text">
              {fs.open_basedir}
            </div>
          </div>
        )}

        {rt.details?.php?.ini_loaded_file && (
          <PathField
            label={t('diag.php_ini')}
            path={rt.details.php.ini_loaded_file}
            copySuccessMessage={t('diag.toast_copied_path')}
            onOpenPathInFiles={onOpenPathInFiles}
            openParentDir
            offlineCachedMode={offlineCachedMode}
            className="@2xl:col-span-2"
          />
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

  const { primaryDonut, secondaryDonut, headlinePct, headlineColor, rows } = useMemo(() => {
    const rtVal = data.runtime ?? {};
    const memVal = data.memory ?? {};
    const statRows: Array<{ label: string; value: string; divider?: boolean; danger?: boolean }> =
      [];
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
            value: `${gc.total_count.toLocaleString()}${
              gc.total_pause_ms !== undefined ? ` / ${formatDurationMs(gc.total_pause_ms)}` : ''
            }`,
            divider: true,
          });
        } else if (gc.gen0_count !== undefined) {
          statRows.push({
            label: t('diag.mem_gc_gen'),
            value: `${(gc.gen0_count ?? 0).toLocaleString()} / ${(gc.gen1_count ?? 0).toLocaleString()} / ${(gc.gen2_count ?? 0).toLocaleString()}`,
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
            value: rtVal.details.jvm.deadlocked_thread_count.toLocaleString(),
            danger: true,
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

    const headColor = thresholdColor(
      pctNum,
      isRequestScoped ? 'var(--primary)' : 'var(--status-ok)'
    );

    return {
      primaryDonut: primary,
      secondaryDonut: secondary,
      headlinePct: pctNum > 0 || model !== 'unavailable' ? `${pctNum.toFixed(1)}%` : '',
      headlineColor: headColor,
      rows: statRows,
    };
  }, [data.memory, data.runtime, container, isJava, isDotnet, isNode, isRequestScoped, model, t]);

  const readableModel = formatMemoryModel(model, t);

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{title}</ZhHeadingText>
        </h2>
        {!memoryUnavailable && (
          <span
            className="font-mono text-xs font-medium tabular-nums"
            style={{ color: headlineColor }}
            data-testid="snap-memory-model"
          >
            {headlinePct ? `${headlinePct} · ${readableModel}` : readableModel}
          </span>
        )}
      </div>

      {memoryUnavailable ? (
        <EmptyState size="row" className="px-0" title={t('empty.diag_memory_unavailable')} />
      ) : (
        <div className="flex flex-col items-center gap-4 @md:flex-row @md:items-start">
          <MemoryCharts primary={primaryDonut} secondary={secondaryDonut} />
          <div className="flex w-full max-w-md min-w-0 flex-1 flex-col divide-y divide-border/40">
            {rows.map((r) => (
              <div
                key={r.label}
                className={cn(
                  'flex items-baseline justify-between gap-3 py-1 text-xs first:pt-0 last:pb-0',
                  r.divider && 'mt-1 border-t border-border/70 pt-2'
                )}
              >
                <span
                  className={cn(
                    'whitespace-nowrap',
                    r.danger ? 'font-medium text-destructive' : 'text-muted-foreground'
                  )}
                >
                  {r.label}
                </span>
                <span
                  className={cn(
                    'font-mono font-medium tabular-nums wrap-anywhere',
                    r.danger ? 'font-semibold text-destructive' : 'text-foreground'
                  )}
                >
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

  const interfaceCountLabel =
    rows.length === 1
      ? t('diag.interface_count_single')
      : t('diag.interfaces_count', { count: rows.length });

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('diag.network')}</ZhHeadingText>
        </h2>
        <div className="flex items-center gap-2 text-xs">
          {net.proxy_detected && (
            <>
              <span className="font-medium text-status-warn">{t('diag.proxy_detected')}</span>
              <span className="text-muted-foreground" aria-hidden="true">
                ·
              </span>
            </>
          )}
          <span className="font-mono tabular-nums text-muted-foreground">
            {interfaceCountLabel}
          </span>
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <ScrollArea className="max-h-60" viewportClassName="pe-4 pb-2">
          {rows.length > 0 ? (
            <Table containerClassName="overflow-visible" className="table-fixed">
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead scope="col" className="h-8 w-[42%] ps-0 pe-3 text-muted-foreground">
                    {t('diag.net_col_interface')}
                  </TableHead>
                  <TableHead scope="col" className="h-8 w-[58%] pe-0 text-muted-foreground">
                    {t('diag.net_col_ips')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((ni) => (
                  <TableRow key={ni.name}>
                    <TableCell className="w-[42%] ps-0 pe-3 align-top font-medium whitespace-normal text-foreground">
                      <div className="flex min-w-0 items-start gap-2">
                        <TooltipLabel content={ni.isUp ? 'UP' : 'DOWN'} touchBehavior="tap">
                          <span
                            tabIndex={0}
                            role="img"
                            aria-label={ni.isUp ? 'UP' : 'DOWN'}
                            className="mt-1 inline-flex size-3 shrink-0 items-center justify-center rounded-full outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                          >
                            <span
                              aria-hidden="true"
                              className={cn(
                                'size-2 rounded-full',
                                ni.isUp ? 'bg-status-ok' : 'bg-muted-foreground/40'
                              )}
                            />
                          </span>
                        </TooltipLabel>
                        <TruncatedTooltip as="span" className="min-w-0 flex-1" content={ni.name}>
                          {ni.name}
                        </TruncatedTooltip>
                      </div>
                    </TableCell>
                    <TableCell className="w-[58%] pe-0 align-top font-mono text-xs wrap-anywhere whitespace-normal text-muted-foreground select-text">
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
          <div className="flex flex-col gap-1 border-t border-border/50 pt-2 font-mono text-xs text-muted-foreground">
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
  offlineCachedMode,
  onOpenPathInFiles,
}: {
  data: SysInfoSnapshotData;
  offlineCachedMode: boolean;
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
          <ZhHeadingText>{t('diag.filesystems')}</ZhHeadingText>
        </h2>
        <span className="font-mono text-xs tabular-nums text-muted-foreground">
          {processed.length}
        </span>
      </div>

      <div className="flex flex-col gap-3">
        <ScrollArea className="max-h-56" viewportClassName="flex flex-col gap-3 pe-4">
          {processed.length > 0 ? (
            processed.map((m) => {
              const level = getUsageThresholdLevel(m.pct);
              const barColorClass =
                level === 'danger'
                  ? 'bg-destructive'
                  : level === 'warn'
                    ? 'bg-status-warn'
                    : 'bg-primary';
              return (
                <div key={m.path} className="flex flex-col gap-2">
                  <div className="flex items-baseline justify-between gap-2 text-xs">
                    <div className="flex min-w-0 items-baseline gap-2">
                      {onOpenPathInFiles ? (
                        <TooltipLabel
                          content={
                            offlineCachedMode
                              ? t('diag.open_in_files_cached')
                              : t('diag.open_path_in_files', { path: m.path })
                          }
                        >
                          <button
                            type="button"
                            className="inline-flex min-w-0 items-center gap-1 rounded-sm px-1 py-1 font-mono font-medium text-primary hover:bg-muted hover:underline focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                            onClick={() => onOpenPathInFiles(m.path)}
                          >
                            <HugeiconsIcon
                              icon={Folder01Icon}
                              strokeWidth={2}
                              className="size-4 shrink-0"
                            />
                            <span className="truncate">{m.path}</span>
                          </button>
                        </TooltipLabel>
                      ) : (
                        <span className="truncate font-mono font-medium text-foreground">
                          {m.path}
                        </span>
                      )}
                      {m.writable === false && (
                        <span className="shrink-0 rounded-sm bg-muted px-1 py-0 font-mono text-2xs font-medium text-secondary-foreground">
                          RO
                        </span>
                      )}
                    </div>
                    <span className="shrink-0 font-mono text-muted-foreground tabular-nums">
                      {m.total > 0
                        ? `${formatBytes(m.used)} / ${formatBytes(m.total)} (${m.pct}%)`
                        : 'N/A'}
                    </span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-muted">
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
          <div className="flex flex-wrap gap-2 border-t border-border/50 pt-2">
            {fs.known_log_dirs.map((dir) =>
              onOpenPathInFiles ? (
                <TooltipLabel
                  key={dir}
                  content={
                    offlineCachedMode
                      ? t('diag.open_in_files_cached')
                      : t('diag.open_path_in_files', { path: dir })
                  }
                >
                  <button
                    type="button"
                    onClick={() => onOpenPathInFiles(dir)}
                    className="inline-flex h-6 items-center gap-1 rounded-sm px-2 font-mono text-xs text-primary hover:bg-muted hover:underline focus-visible:ring-1 focus-visible:ring-ring/50 outline-none"
                  >
                    <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-4" />
                    {dir}
                  </button>
                </TooltipLabel>
              ) : (
                <span key={dir} className="font-mono text-xs text-muted-foreground">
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
  searchInputRef,
}: {
  data: SysInfoSnapshotData;
  searchInputRef?: React.RefObject<HTMLInputElement | null>;
}) {
  const { t } = useI18n();
  const [modFilter, setModFilter] = useState('');
  const [expandDisabledFns, setExpandDisabledFns] = useState(false);
  const caps = data.capabilities;
  const ext = data.extensions;

  const jvmDetails = data.runtime?.details?.jvm;
  const hasJvmIntrospection = Boolean(
    jvmDetails &&
    (jvmDetails.classloader_classes_readable !== undefined ||
      jvmDetails.thread_locals_readable !== undefined ||
      jvmDetails.diagnostic_command !== undefined ||
      jvmDetails.heap_dump !== undefined)
  );

  const capGroups = useMemo(() => {
    if (!caps) return [];
    const runtimeLang = (data.runtime?.language || '').toLowerCase();
    const dotnetDetails = data.runtime?.details?.dotnet;
    const isDotNetFramework =
      runtimeLang === 'dotnet' &&
      (dotnetDetails?.is_core === false ||
        (dotnetDetails?.is_core !== true &&
          /framework/i.test(
            [
              dotnetDetails?.framework_description,
              data.runtime?.framework,
              data.runtime?.language_version,
            ]
              .filter(Boolean)
              .join(' ')
          )));
    const collectibleLoaderLabel =
      runtimeLang === 'dotnet'
        ? isDotNetFramework
          ? t('diag.cap_collectible_loader_dotnet_framework')
          : t('diag.cap_collectible_loader_dotnet')
        : runtimeLang === 'nodejs' || runtimeLang === 'node'
          ? t('diag.cap_collectible_loader_nodejs')
          : runtimeLang === 'java'
            ? t('diag.cap_collectible_loader')
            : t('diag.cap_collectible_loader_generic');
    const groups: Array<{
      title: string;
      testId?: string;
      items: Array<{ label: string; on: boolean }>;
    }> = [
      {
        title: t('diag.cap_group_loader'),
        items: [
          { label: t('diag.cap_memory_resident'), on: Boolean(caps.memory_resident) },
          { label: collectibleLoaderLabel, on: Boolean(caps.collectible_plugin_loader) },
          { label: t('diag.cap_non_blocking'), on: Boolean(caps.non_blocking_only) },
        ],
      },
      {
        title: t('diag.cap_group_transport'),
        items: [
          { label: t('diag.cap_websocket'), on: Boolean(caps.websocket_upgrade) },
          { label: t('diag.cap_http2'), on: Boolean(caps.http2_supported) },
          { label: t('diag.cap_chunked'), on: Boolean(caps.downstream_chunked_streaming) },
        ],
      },
      {
        title: t('diag.cap_group_network'),
        items: [
          { label: t('diag.cap_outbound_http'), on: Boolean(caps.outbound_http) },
          { label: t('diag.cap_outbound_tcp'), on: Boolean(caps.outbound_tcp) },
          { label: t('diag.cap_dns'), on: Boolean(caps.dns_resolve) },
        ],
      },
      {
        title: t('diag.cap_group_host'),
        items: [
          { label: t('diag.cap_exec'), on: Boolean(caps.exec_subprocess) },
          { label: t('diag.cap_fs_read'), on: Boolean(caps.fs_read) },
          { label: t('diag.cap_temp_write'), on: Boolean(caps.fs_write_temp) },
        ],
      },
    ];
    if (hasJvmIntrospection && jvmDetails) {
      groups.push({
        title: t('diag.cap_group_jvm_introspection'),
        testId: 'diag-cap-group-jvm-introspection',
        items: [
          {
            label: t('diag.cap_jvm_module_unrestricted'),
            on: jvmDetails.module_access_restricted === false,
          },
          {
            label: t('diag.cap_jvm_cl_classes'),
            on: Boolean(jvmDetails.classloader_classes_readable),
          },
          {
            label: t('diag.cap_jvm_thread_locals'),
            on: Boolean(jvmDetails.thread_locals_readable),
          },
          { label: t('diag.cap_jvm_diag_cmd'), on: Boolean(jvmDetails.diagnostic_command) },
          { label: t('diag.cap_jvm_heap_dump'), on: Boolean(jvmDetails.heap_dump) },
          { label: t('diag.cap_jvm_deadlock'), on: Boolean(jvmDetails.deadlock_detection) },
          { label: t('diag.cap_jvm_lock_details'), on: Boolean(jvmDetails.lock_details) },
          { label: t('diag.cap_jvm_thread_cpu'), on: Boolean(jvmDetails.thread_cpu_time) },
        ],
      });
    }
    return groups;
  }, [
    caps,
    data.runtime?.details?.dotnet,
    data.runtime?.framework,
    data.runtime?.language,
    data.runtime?.language_version,
    hasJvmIntrospection,
    jvmDetails,
    t,
  ]);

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

  const totalReportedModules = ext?.loaded_count ?? ext?.modules?.length ?? 0;

  return (
    <div className="flex flex-col gap-4 pt-2">
      {capGroups.length > 0 && (
        <div className="grid grid-cols-1 gap-4 @xl:grid-cols-2 @4xl:grid-cols-4">
          {capGroups.map((group) => (
            <div key={group.title} data-testid={group.testId} className="flex flex-col gap-2">
              <div className="text-2xs font-medium text-muted-foreground">{group.title}</div>
              <div className="flex flex-col gap-2">
                {group.items.map((c) => (
                  <div
                    key={c.label}
                    className={cn(
                      'flex items-center gap-2 text-xs',
                      c.on ? 'font-medium text-foreground' : 'text-muted-foreground'
                    )}
                  >
                    <HugeiconsIcon
                      icon={c.on ? Tick02Icon : MinusSignIcon}
                      strokeWidth={2}
                      aria-hidden="true"
                      className={cn(
                        'size-4 shrink-0',
                        c.on ? 'text-status-ok' : 'text-muted-foreground'
                      )}
                    />
                    <span>{c.label}</span>
                    <span className="sr-only">
                      {c.on ? t('diag.cap_supported') : t('diag.cap_unsupported')}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}

      {(caps?.local_cache_store ||
        (caps?.crypto_native && caps.crypto_native.length > 0) ||
        (ext?.db_drivers && ext.db_drivers.length > 0) ||
        (ext?.web_frameworks && ext.web_frameworks.length > 0) ||
        (ext?.disabled_functions && ext.disabled_functions.length > 0)) && (
        <div className="flex flex-col gap-2 font-mono text-xs">
          {caps?.local_cache_store && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.cache_store')}</span>
              <span className="text-foreground select-text">{caps.local_cache_store}</span>
            </div>
          )}
          {caps?.crypto_native && caps.crypto_native.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.native_crypto')}</span>
              <span className="text-foreground select-text">{caps.crypto_native.join(', ')}</span>
            </div>
          )}
          {ext?.db_drivers && ext.db_drivers.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.db_drivers')}</span>
              <span className="text-foreground select-text">{ext.db_drivers.join(', ')}</span>
            </div>
          )}
          {ext?.web_frameworks && ext.web_frameworks.length > 0 && (
            <div>
              <span className="font-sans text-muted-foreground">{t('diag.web_frameworks')}</span>
              <span className="text-foreground select-text">{ext.web_frameworks.join(', ')}</span>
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
                  className="ms-2 font-sans text-xs text-primary hover:underline"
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

      {ext?.modules && ext.modules.length > 0 && (
        <div className="flex flex-col gap-3 border-t border-border/60 pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('diag.loaded_modules_title', {
                shown: filteredModules.length,
                total: totalReportedModules,
              })}
            </span>
            <InputGroup size="sm" className="w-56 sm:w-64">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                ref={searchInputRef}
                aria-label={t('diag.filter_modules')}
                placeholder={t('diag.filter_modules')}
                value={modFilter}
                onChange={(e) => setModFilter(e.target.value)}
              />
              {modFilter ? (
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('common.clear')}
                    onClick={() => setModFilter('')}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                  </InputGroupButton>
                </InputGroupAddon>
              ) : (
                <InputGroupAddon align="inline-end">
                  <Kbd aria-hidden="true">/</Kbd>
                </InputGroupAddon>
              )}
            </InputGroup>
          </div>

          {filteredModules.length > 0 ? (
            <ScrollArea
              className="max-h-48"
              viewportClassName="flex flex-wrap gap-x-4 gap-y-2 pe-4 font-mono text-xs text-foreground select-text"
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
          )}
        </div>
      )}
    </div>
  );
});

/* ==================== Main DiagnosticsView ==================== */
export const DiagnosticsView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  onRefreshSites,
  onLatestSnapshotLoaded,
  onOpenPathInFiles,
  onReconnect,
  reconnecting = false,
}) => {
  const isActiveRef = useTabActiveRef('diagnostics');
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
  const [activeTab, setActiveTab] = useState<DiagnosticsDetailTab>(
    () => preferences?.active_tab ?? 'props'
  );
  const [busy, setBusy] = useState(false);

  const hydratedPrefsSiteRef = useRef<string | null>(
    preferences?.active_tab !== undefined ? site.id : null
  );
  const userSelectedTabRef = useRef(false);

  useEffect(() => {
    hydratedPrefsSiteRef.current = preferences?.active_tab !== undefined ? site.id : null;
    userSelectedTabRef.current = false;
    setActiveTab(preferences?.active_tab ?? 'props');
    // Only reset hydration state when switching sites.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [site.id]);

  useEffect(() => {
    if (hydratedPrefsSiteRef.current === site.id) return;
    if (preferences?.active_tab === undefined) return;
    hydratedPrefsSiteRef.current = site.id;
    if (!userSelectedTabRef.current) {
      setActiveTab(preferences.active_tab);
    }
  }, [site.id, preferences?.active_tab]);
  const showCollectSpinner = useDelayedLoading(busy);

  const propsSearchRef = useRef<HTMLInputElement | null>(null);
  const envSearchRef = useRef<HTMLInputElement | null>(null);
  const capsSearchRef = useRef<HTMLInputElement | null>(null);
  const rawSearchRef = useRef<HTMLInputElement | null>(null);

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
  const historySeqRef = useRef(0);
  const historyAbortRef = useRef<AbortController | null>(null);

  const loadHistory = useCallback(async () => {
    const seq = ++historySeqRef.current;
    historyAbortRef.current?.abort();
    const ctrl = new AbortController();
    historyAbortRef.current = ctrl;
    if (!historyLoadedOnceRef.current) {
      setHistoryLoading(true);
    }
    try {
      const [snRes, runRes] = await Promise.all([
        api.listSnapshots(site.id, ctrl.signal),
        api.listRuns(site.id, ctrl.signal),
      ]);
      if (seq !== historySeqRef.current || ctrl.signal.aborted) return;
      const list = snRes.snapshots || [];
      setSnapshots(list);
      setRuns(runRes.runs || []);
      setHistoryError(null);
      setHistoryLoadedOnce(true);
      if (list.length > 0) {
        setSelectedRunId((prev) => {
          const nextSelected = list.some((s) => s.run_id === prev) ? prev : list[0].run_id;
          setCompareBaseRunId((prevBase) =>
            reconcileCompareBaseRunId(list, nextSelected, prevBase)
          );
          return nextSelected;
        });
      } else {
        setSelectedRunId('');
        setCompareBaseRunId('');
      }
    } catch (err) {
      if (seq !== historySeqRef.current || ctrl.signal.aborted) return;
      setHistoryError(classifyError(err, localeRef.current));
    } finally {
      if (historyAbortRef.current === ctrl) {
        historyAbortRef.current = null;
      }
      if (seq === historySeqRef.current && !ctrl.signal.aborted) {
        setHistoryLoading(false);
      }
    }
  }, [site.id]);

  useEffect(() => {
    const seqRef = historySeqRef;
    seqRef.current++;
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
    return () => {
      seqRef.current++;
      historyAbortRef.current?.abort();
      historyAbortRef.current = null;
    };
  }, [loadHistory]);

  // Prevent self-comparison whenever the active snapshot or snapshot list changes.
  useEffect(() => {
    if (snapshots.length < 2) {
      setCompareBaseRunId('');
      if (compareMode) setCompareMode(false);
      return;
    }
    const effectiveSelected = selectedRunId || snapshots[0].run_id;
    setCompareBaseRunId((prev) => reconcileCompareBaseRunId(snapshots, effectiveSelected, prev));
  }, [snapshots, selectedRunId, compareMode]);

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

    const ctrl = new AbortController();
    setLoadingBody(true);
    setBodyError(null);
    api
      .getSnapshot(site.id, selectedRunId, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        if (res.snapshot?.run_id) {
          setSnapshotBodies((prev) => ({ ...prev, [res.snapshot.run_id]: res.snapshot }));
        }
        setBodyError(null);
      })
      .catch((err) => {
        if (!ctrl.signal.aborted) setBodyError(classifyError(err, locale));
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoadingBody(false);
      });
    return () => {
      ctrl.abort();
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

    const ctrl = new AbortController();
    setCompareBaseLoading(true);
    setCompareBaseErrorRaw(null);
    api
      .getSnapshot(site.id, compareBaseRunId, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        if (res.snapshot?.run_id) {
          setSnapshotBodies((prev) => ({ ...prev, [res.snapshot.run_id]: res.snapshot }));
        }
        setCompareBaseErrorRaw(null);
      })
      .catch((err) => {
        if (!ctrl.signal.aborted) setCompareBaseErrorRaw(err);
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setCompareBaseLoading(false);
      });
    return () => {
      ctrl.abort();
    };
  }, [site.id, compareMode, compareBaseRunId, snapshots, snapshotBodies, compareBaseRetryNonce]);

  // Scoped keyboard shortcuts: / focuses active tab search, C toggles compare, [ / ] step snapshots.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if (e.metaKey || e.ctrlKey || e.altKey || isEditableEventTarget(e.target)) return;

      if (e.key === '/') {
        const refMap: Record<string, React.RefObject<HTMLInputElement | null>> = {
          props: propsSearchRef,
          env: envSearchRef,
          caps: capsSearchRef,
          raw: rawSearchRef,
        };
        const targetRef = refMap[activeTab];
        if (targetRef?.current) {
          e.preventDefault();
          targetRef.current.focus();
          targetRef.current.select();
        }
        return;
      }

      if ((e.key === 'c' || e.key === 'C') && snapshots.length >= 2) {
        e.preventDefault();
        setCompareMode((v) => !v);
        return;
      }

      if ((e.key === '[' || e.key === ']') && snapshots.length >= 2) {
        const currentIdx = snapshots.findIndex(
          (s) => s.run_id === (selectedRunId || snapshots[0].run_id)
        );
        if (currentIdx === -1) return;
        // Snapshots are newest-first: '[' steps older (+1), ']' steps newer (-1).
        const nextIdx = e.key === '[' ? currentIdx + 1 : currentIdx - 1;
        if (nextIdx >= 0 && nextIdx < snapshots.length) {
          e.preventDefault();
          setSelectedRunId(snapshots[nextIdx].run_id);
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [activeTab, isActiveRef, snapshots, selectedRunId]);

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

  const activeSnapIndex = useMemo(() => {
    if (!activeSnap) return -1;
    return snapshots.findIndex((s) => s.run_id === activeSnap.run_id);
  }, [snapshots, activeSnap]);

  const isViewingHistorical = Boolean(activeSnap && snapshots.length > 1 && activeSnapIndex > 0);

  const parsedBody = useMemo<SysInfoSnapshotData | null>(() => {
    if (!activeSnap?.body_json) return null;
    try {
      return JSON.parse(activeSnap.body_json) as SysInfoSnapshotData;
    } catch {
      return null;
    }
  }, [activeSnap]);

  // Only push parsed data to parent workspace state when viewing the latest snapshot.
  useEffect(() => {
    if (
      onLatestSnapshotLoaded &&
      parsedBody &&
      activeSnap &&
      snapshots[0]?.run_id === activeSnap.run_id
    ) {
      onLatestSnapshotLoaded(parsedBody);
    }
  }, [onLatestSnapshotLoaded, parsedBody, activeSnap, snapshots]);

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

  const snapshotDiffRows = useMemo(
    () =>
      compareMode && activeSnap
        ? computeSnapshotDiff(compareBaseRunId, activeSnap.run_id, compareBaseBody, parsedBody)
        : [],
    [compareMode, activeSnap, compareBaseRunId, compareBaseBody, parsedBody]
  );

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

  const capabilityCountSummary = useMemo(() => {
    const c = parsedBody?.capabilities;
    if (!c) return null;
    const flags = [
      c.memory_resident,
      c.collectible_plugin_loader,
      c.non_blocking_only,
      c.websocket_upgrade,
      c.http2_supported,
      c.downstream_chunked_streaming,
      c.outbound_http,
      c.outbound_tcp,
      c.dns_resolve,
      c.exec_subprocess,
      c.fs_read,
      c.fs_write_temp,
    ];
    const enabled = flags.filter(Boolean).length;
    return `${enabled}/${flags.length}`;
  }, [parsedBody]);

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
    await copyWithToast(
      activeSnap.summary_text,
      t('diag.toast_copied_summary', { bytes: summaryByteLength }),
      t('common.copy_failed')
    );
  }

  async function handleCopyRawJson() {
    if (!prettyRawJson) return;
    await copyWithToast(prettyRawJson, t('diag.toast_copied_json'), t('common.copy_failed'));
  }

  async function handleExportSnapshotJson() {
    if (!activeSnap || !prettyRawJson) return;
    const safeName = site.name.replace(/[^a-zA-Z0-9._-]+/g, '_');
    const filename = `${safeName}-${activeSnap.run_id}.json`;
    try {
      const res = await saveFileWithPicker({
        filename,
        content: prettyRawJson,
        encoding: 'utf8',
        contentType: 'application/json;charset=utf-8',
      });
      if (res.status === 'saved') {
        pushToast(t('diag.toast_exported', { filename }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  const rootRef = useRef<HTMLDivElement | null>(null);
  const pageScrollActions = usePageScrollActions();
  const setPageLandmarks = pageScrollActions?.setLandmarks;

  const collectLandmarksRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!setPageLandmarks) return;
    const root = rootRef.current;
    if (!root) {
      setPageLandmarks([]);
      return;
    }

    const collect = () => {
      if (!isActiveRef.current) {
        setPageLandmarks([]);
        return;
      }
      const headings = Array.from(root.querySelectorAll<HTMLElement>('h2'));
      if (headings.length === 0) {
        setPageLandmarks([]);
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
      setPageLandmarks(items);
    };

    collectLandmarksRef.current = collect;
    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(root);
    }
    window.addEventListener('resize', collect, { passive: true });
    return () => {
      collectLandmarksRef.current = null;
      cancelAnimationFrame(rafId);
      ro?.disconnect();
      window.removeEventListener('resize', collect);
      setPageLandmarks([]);
    };
  }, [setPageLandmarks, isActiveRef, activeSnap?.run_id, activeTab, compareMode, parsedBody]);

  useOnTabActiveChange('diagnostics', (active) => {
    if (!setPageLandmarks) return;
    if (!active) {
      setPageLandmarks([]);
      return;
    }
    window.requestAnimationFrame(() => {
      collectLandmarksRef.current?.();
    });
  });

  const showStatusStrip =
    (historyLoading && !historyLoadedOnce) || snapshots.length > 0 || Boolean(latestRun);
  const latestSnapshotRel = snapshots[0] ? formatRelativeTime(snapshots[0].received_at, t) : '';
  const knownOsFamily = (
    parsedBody?.host?.os_family ||
    site.host_os?.os_family ||
    ''
  ).toLowerCase();
  const isLinuxTarget = knownOsFamily === 'linux';
  const canShowLinuxAudit = isLinuxTarget && site.runtime === 'java';
  const effectiveActiveTab: DiagnosticsDetailTab =
    !canShowLinuxAudit && activeTab === 'linux_audit' ? 'props' : activeTab;

  useEffect(() => {
    if (activeTab !== 'linux_audit') return;
    if (site.runtime !== 'java' || (knownOsFamily !== '' && knownOsFamily !== 'linux')) {
      setActiveTab('props');
    }
  }, [activeTab, knownOsFamily, site.runtime]);

  return (
    <div ref={rootRef} className="@container flex flex-col gap-6" data-testid="diagnostics-view">
      {archived && (
        <Alert>
          <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} />
          <AlertDescription>{t('diag.archived_notice')}</AlertDescription>
        </Alert>
      )}

      {/* Top Control & Compact Status Bar */}
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          {snapshots.length > 0 ? (
            <div className="flex w-full min-w-0 items-center gap-2 @2xl:w-auto @2xl:flex-1">
              <NativeSelect
                size="sm"
                className="min-w-56 max-w-96 flex-1 font-mono"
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
              {snapshots.length >= 2 && (
                <TooltipLabel content={t('diag.select_snapshot_aria')}>
                  <KbdGroup
                    aria-hidden="true"
                    data-testid="diag-snapshot-nav-kbd"
                    className="hidden shrink-0 @xl:inline-flex"
                  >
                    <Kbd>[</Kbd>
                    <Kbd>]</Kbd>
                  </KbdGroup>
                </TooltipLabel>
              )}
              <TooltipLabel content={t('diag.reload_history_tooltip')}>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('diag.reload_history_tooltip')}
                  onClick={loadHistory}
                  disabled={busy}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                </Button>
              </TooltipLabel>
            </div>
          ) : (
            <div />
          )}

          <div className="flex flex-wrap items-center gap-2">
            {snapshots.length === 0 && (
              <TooltipLabel content={t('diag.reload_history_tooltip')}>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('diag.reload_history_tooltip')}
                  onClick={loadHistory}
                  disabled={busy}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                </Button>
              </TooltipLabel>
            )}
            {snapshots.length >= 2 && (
              <TooltipLabel content={t('diag.compare_shortcut_tooltip')}>
                <Button
                  variant={compareMode ? 'secondary' : 'outline'}
                  size="sm"
                  className={cn(compareMode && 'border-primary/40 text-primary')}
                  data-testid="diag-compare-btn"
                  aria-pressed={compareMode}
                  onClick={() => setCompareMode((v) => !v)}
                >
                  {compareMode ? t('diag.exit_compare') : t('diag.compare')}
                </Button>
              </TooltipLabel>
            )}
            {activeSnap && parsedBody && (
              <Button
                variant="outline"
                size="sm"
                data-testid="diag-export-json-btn"
                onClick={() => void handleExportSnapshotJson()}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('diag.export_json')}
              </Button>
            )}
            <DisabledTooltipWrapper
              reason={isOffline ? t('diag.collect_offline_tooltip') : undefined}
            >
              <Button
                size="sm"
                className="dark:disabled:opacity-60"
                data-testid="collect-snapshot-btn"
                onClick={handleCollect}
                disabled={busy || !canCollect}
              >
                {showCollectSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {showCollectSpinner ? t('diag.collecting') : t('diag.collect')}
              </Button>
            </DisabledTooltipWrapper>
          </div>
        </div>

        {showStatusStrip && (
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs text-muted-foreground">
            <div className="flex flex-wrap items-baseline gap-2" data-testid="latest-attempt-card">
              <span>{t('diag.latest_attempt')}</span>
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
                  {latestRun.status !== 'succeeded' && (
                    <span className="font-mono text-muted-foreground">{latestRun.id}</span>
                  )}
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
              ) : (
                <Skeleton className="h-4 w-20" />
              )}
            </div>

            <div
              className="flex flex-wrap items-baseline gap-2"
              data-testid="latest-succeeded-card"
            >
              <span>{t('diag.latest_snapshot')}</span>
              {snapshots.length > 0 ? (
                <>
                  <span className="font-medium text-status-ok">
                    {t('diag.saved_count', { count: snapshots.length })}
                  </span>
                  <span className="font-mono" data-testid="latest-snapshot-id">
                    {snapshots[0].run_id}
                  </span>
                  {latestSnapshotRel && (
                    <TooltipLabel content={formatTimestampWithZone(snapshots[0].received_at)}>
                      <span className="tabular-nums">
                        · {latestSnapshotRel} · {snapshots[0].runtime}
                      </span>
                    </TooltipLabel>
                  )}
                </>
              ) : (
                <Skeleton className="h-4 w-20" />
              )}
            </div>
          </div>
        )}
      </div>

      {isViewingHistorical && activeSnap && snapshots[0] && (
        <div
          data-testid="diag-historical-banner"
          className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-status-warn/35 bg-status-warn/8 px-4 py-2 text-xs"
        >
          <div className="flex items-center gap-2 text-status-warn">
            <HugeiconsIcon
              icon={InformationCircleIcon}
              strokeWidth={2}
              className="size-4 shrink-0"
            />
            <span className="font-medium">
              {t('diag.viewing_historical', {
                seq: snapshots.length - activeSnapIndex,
                total: snapshots.length,
                time: formatTimestamp(activeSnap.received_at),
              })}
            </span>
          </div>
          <Button
            type="button"
            size="xs"
            variant="outline"
            onClick={() => setSelectedRunId(snapshots[0].run_id)}
          >
            {t('diag.return_to_latest')}
          </Button>
        </div>
      )}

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
              <div className="grid grid-cols-1 gap-6 @5xl:grid-cols-3">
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
          const emptyActions = canCollect
            ? ([
                {
                  label: t('diag.collect'),
                  onClick: () => void handleCollect(),
                  variant: 'primary',
                  busy,
                },
              ] as const)
            : isOffline && !archived && onReconnect
              ? ([
                  {
                    label: reconnecting ? t('ws.reconnecting') : t('ws.reconnect'),
                    onClick: onReconnect,
                    variant: 'primary',
                    busy: reconnecting,
                  },
                ] as const)
              : undefined;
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
                    : t('empty.diag_offline_first_desc')
              }
              actions={emptyActions}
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
              <div className="grid grid-cols-1 gap-6 @5xl:grid-cols-3">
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
          <div className="flex flex-col gap-6" data-testid="snapshot-detail-panel">
            {/* Operational & Security Triage Strip */}
            <TriageStrip data={parsedBody} />

            {/* Snapshot Diff */}
            {compareMode && snapshots.length >= 2 && (
              <SnapshotDiffPanel
                snapshots={snapshots}
                activeSnap={activeSnap}
                compareBaseRunId={compareBaseRunId}
                onChangeBaseRunId={setCompareBaseRunId}
                compareBaseError={compareBaseError}
                compareBaseLoading={compareBaseLoading}
                compareBaseLoaded={compareBaseLoaded}
                hasBaseBody={Boolean(compareBaseBody)}
                onRetryBase={retryCompareBase}
                diffRows={snapshotDiffRows}
              />
            )}

            {/* Operating System */}
            <OsWidget data={parsedBody} />

            {/* Process & Runtime */}
            <ProcessWidget
              data={parsedBody}
              offlineCachedMode={offlineCachedMode}
              onOpenPathInFiles={onOpenPathInFiles}
            />

            {/* Memory, Network, File Systems */}
            <div className="grid grid-cols-1 gap-4 border-t border-border/60 pt-6 @5xl:grid-cols-3">
              <MemoryWidget data={parsedBody} />
              <NetworkWidget data={parsedBody} />
              <FileSystemWidget
                data={parsedBody}
                offlineCachedMode={offlineCachedMode}
                onOpenPathInFiles={onOpenPathInFiles}
              />
            </div>

            {/* Searchable Tables */}
            <div className="border-t border-border/60 pt-6">
              <Tabs
                value={effectiveActiveTab}
                onValueChange={(next) => {
                  const tab = next as DiagnosticsDetailTab;
                  userSelectedTabRef.current = true;
                  hydratedPrefsSiteRef.current = site.id;
                  setActiveTab(tab);
                  onUpdatePreferences?.({ active_tab: tab });
                }}
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <TabsList aria-label={t('diag.details_tabs_aria')}>
                    <TabsTrigger value="props" data-testid="diag-tab-props">
                      {t('diag.tab_props')}
                      <span className="ms-1 font-mono text-2xs tabular-nums text-muted-foreground">
                        {Object.keys(runtimeProps).length}
                      </span>
                    </TabsTrigger>
                    <TabsTrigger value="env" data-testid="diag-tab-env">
                      {t('diag.tab_env')}
                      <span className="ms-1 font-mono text-2xs tabular-nums text-muted-foreground">
                        {Object.keys(envRecord).length}
                      </span>
                    </TabsTrigger>
                    <TabsTrigger value="caps" data-testid="diag-tab-caps">
                      {t('diag.tab_caps')}
                      {capabilityCountSummary && (
                        <span className="ms-1 font-mono text-2xs tabular-nums text-muted-foreground">
                          {capabilityCountSummary}
                        </span>
                      )}
                    </TabsTrigger>
                    {canShowLinuxAudit && (
                      <TabsTrigger value="linux_audit" data-testid="diag-tab-linux-audit">
                        {t('diag.tab_linux_audit')}
                      </TabsTrigger>
                    )}
                    <TabsTrigger value="raw" data-testid="diag-tab-raw">
                      {t('diag.tab_raw')}
                    </TabsTrigger>
                  </TabsList>
                  <TooltipLabel content={t('diag.filter_placeholder')}>
                    <span
                      aria-hidden="true"
                      data-testid="diag-search-shortcut-kbd"
                      className="hidden items-center gap-1 text-2xs text-muted-foreground sm:inline-flex"
                    >
                      <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-3" />
                      <Kbd>/</Kbd>
                    </span>
                  </TooltipLabel>
                </div>

                <TabsContent value="props">
                  <KeyValueList
                    data={runtimeProps}
                    emptyText={t('diag.empty_props')}
                    noMatchKey="empty.kv_no_match_props"
                    searchInputRef={propsSearchRef}
                  />
                </TabsContent>

                <TabsContent value="env">
                  <KeyValueList
                    data={envRecord}
                    emptyText={t('diag.empty_env')}
                    noMatchKey="empty.kv_no_match_env"
                    testId="snap-env-tags"
                    searchInputRef={envSearchRef}
                  />
                </TabsContent>

                <TabsContent value="caps">
                  <CapabilitiesAndExtensionsPanel
                    data={parsedBody}
                    searchInputRef={capsSearchRef}
                  />
                </TabsContent>

                {canShowLinuxAudit && (
                  <TabsContent value="linux_audit">
                    <LinuxAuditPanel
                      siteId={site.id}
                      offlineCachedMode={offlineCachedMode}
                      isLinuxTarget={isLinuxTarget}
                    />
                  </TabsContent>
                )}

                <TabsContent value="raw">
                  <RawJsonPanel
                    schemaVersion={activeSnap.schema_version}
                    prettyJson={prettyRawJson}
                    onCopyJson={() => void handleCopyRawJson()}
                    searchInputRef={rawSearchRef}
                  />
                </TabsContent>
              </Tabs>
            </div>

            {/* AI Compact Summary */}
            <section className="flex flex-col gap-2 border-t border-border/60 pt-6">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                  <h2 className="font-heading text-sm font-semibold text-foreground">
                    <ZhHeadingText>{t('diag.ai_summary')}</ZhHeadingText>
                  </h2>
                  <span className="font-mono text-xs tabular-nums text-muted-foreground">
                    {summaryByteLength} / 2048 B · {activeSnap.run_id}
                  </span>
                  <span className="text-xs text-muted-foreground">{t('diag.ai_summary_hint')}</span>
                </div>
                <Button
                  size="xs"
                  variant="outline"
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
                  className="max-h-40 rounded-md bg-muted/35"
                  viewportClassName="px-3 pt-2 pe-4 pb-4 font-mono text-xs leading-relaxed whitespace-pre-wrap wrap-anywhere text-foreground select-text"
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
