import React, { useMemo } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  CodeIcon,
  CpuIcon,
  Database01Icon,
  HistoryIcon,
  InformationCircleIcon,
  RefreshIcon,
  Search01Icon,
  ShieldAlertIcon,
} from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  summarizeRuntimeCapabilities,
  type JavaInspectorCapabilityDef,
} from '@/lib/javaInspectorHelpers';
import { formatLocalDateTime } from '@/lib/time';
import type { JavaInspectorPrimaryView, JavaInspectorProbeData } from '@/types';

import { asRecord, asStr, formatUptimeMs } from './shared';

const NAV_ITEMS: ReadonlyArray<{
  id: JavaInspectorPrimaryView;
  labelKey: 'ji.nav_classes' | 'ji.nav_objects' | 'ji.nav_threads' | 'ji.nav_heap';
  icon: typeof CodeIcon;
}> = [
  { id: 'classes', labelKey: 'ji.nav_classes', icon: CodeIcon },
  { id: 'objects', labelKey: 'ji.nav_objects', icon: Search01Icon },
  { id: 'threads', labelKey: 'ji.nav_threads', icon: CpuIcon },
  { id: 'heap', labelKey: 'ji.nav_heap', icon: Database01Icon },
];

const CAPABILITY_I18N: Record<
  JavaInspectorCapabilityDef['key'],
  { labelKey: I18nKey; descKey: I18nKey }
> = {
  thread_mxbean: { labelKey: 'ji.cap_thread_mxbean', descKey: 'ji.cap_thread_mxbean_desc' },
  deadlock_detection: {
    labelKey: 'ji.cap_deadlock_detection',
    descKey: 'ji.cap_deadlock_detection_desc',
  },
  lock_details: { labelKey: 'ji.cap_lock_details', descKey: 'ji.cap_lock_details_desc' },
  thread_cpu_time: { labelKey: 'ji.cap_thread_cpu_time', descKey: 'ji.cap_thread_cpu_time_desc' },
  diagnostic_command: {
    labelKey: 'ji.cap_diagnostic_command',
    descKey: 'ji.cap_diagnostic_command_desc',
  },
  heap_dump: { labelKey: 'ji.cap_heap_dump', descKey: 'ji.cap_heap_dump_desc' },
  classloader_classes_readable: {
    labelKey: 'ji.cap_classloader_classes_readable',
    descKey: 'ji.cap_classloader_classes_readable_desc',
  },
  thread_locals_readable: {
    labelKey: 'ji.cap_thread_locals_readable',
    descKey: 'ji.cap_thread_locals_readable_desc',
  },
  module_access_restricted: {
    labelKey: 'ji.cap_module_access_restricted',
    descKey: 'ji.cap_module_access_restricted_desc',
  },
};

interface Props {
  activeView: JavaInspectorPrimaryView;
  onSelectView: (view: JavaInspectorPrimaryView) => void;
  probeData: JavaInspectorProbeData | null;
  probing: boolean;
  liveDisabled: boolean;
  offlineCachedMode?: boolean;
  onProbe: () => void;
  historyOpen: boolean;
  historyCount: number;
  isRunning: boolean;
  onToggleHistory: () => void;
}

export const JavaInspectorTopBar: React.FC<Props> = ({
  activeView,
  onSelectView,
  probeData,
  probing,
  liveDisabled,
  offlineCachedMode = false,
  onProbe,
  historyOpen,
  historyCount,
  isRunning,
  onToggleHistory,
}) => {
  const { t } = useI18n();
  const probeRec = useMemo(() => asRecord(probeData), [probeData]);
  const capSummary = useMemo(
    () => summarizeRuntimeCapabilities(probeData?.capabilities),
    [probeData?.capabilities]
  );

  const vmName = asStr(probeRec.java_vm_name || probeData?.vm_name, '');
  const vmVendor = asStr(probeRec.java_vendor || probeData?.vm_vendor, '');
  const startTimeMs = Number(probeRec.start_time_ms);
  const startTimeDisplay =
    Number.isFinite(startTimeMs) && startTimeMs > 0
      ? formatLocalDateTime(new Date(startTimeMs).toISOString())
      : '';

  return (
    <section className="flex shrink-0 flex-col gap-2 rounded-xl border border-border bg-card p-3">
      {/* Row 1: Single-line runtime summary bar aligned with JavaWorkbenchShell */}
      <div
        className="flex flex-wrap items-center justify-between gap-2"
        data-testid="ji-runtime-summary"
      >
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <h2 className="shrink-0 text-sm font-semibold text-foreground">{t('ji.title')}</h2>
          <div className="flex min-w-0 flex-wrap items-center gap-1">
            {probeData ? (
              <>
                <Badge variant="secondary" className="font-mono text-2xs">
                  <span className="truncate">{probeData.java_version || '-'}</span>
                </Badge>
                {probeData.pid && (
                  <Badge variant="outline" className="font-mono text-2xs">
                    <span className="truncate">{`PID ${probeData.pid}`}</span>
                  </Badge>
                )}
                {probeData.uptime_ms !== undefined && (
                  <Badge variant="outline" className="font-mono text-2xs">
                    <span className="truncate">{`up ${formatUptimeMs(probeData.uptime_ms)}`}</span>
                  </Badge>
                )}
                {probeData.os_name && (
                  <Badge variant="outline" className="font-mono text-2xs">
                    <span className="truncate">
                      {`${probeData.os_name}${probeData.os_arch ? `/${probeData.os_arch}` : ''}`}
                    </span>
                  </Badge>
                )}
              </>
            ) : (
              <Badge variant="outline" className="text-2xs">
                <span className="truncate">{probing ? t('ji.probing') : t('ji.probe_empty')}</span>
              </Badge>
            )}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Popover>
            <PopoverTrigger
              render={
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="ji-capabilities-trigger"
                />
              }
            >
              <HugeiconsIcon
                icon={
                  probeData && capSummary.ready === capSummary.total
                    ? CheckmarkCircle02Icon
                    : InformationCircleIcon
                }
                strokeWidth={2}
                data-icon="inline-start"
              />
              <span>
                {probeData
                  ? t('ji.capabilities_pill', {
                      ready: capSummary.ready,
                      total: capSummary.total,
                    })
                  : t('ji.capabilities_title')}
              </span>
            </PopoverTrigger>
            <PopoverContent
              align="end"
              size="sm"
              className="w-96 max-w-screen"
              data-testid="ji-capabilities-popover"
            >
              <div className="flex flex-col gap-3">
                <div className="flex flex-col gap-1 border-b border-border pb-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-foreground">
                      {t('ji.capabilities_title')}
                    </span>
                    <Badge
                      variant={capSummary.ready === capSummary.total ? 'success' : 'secondary'}
                      className="font-mono text-3xs"
                    >
                      <span>
                        {capSummary.ready}/{capSummary.total}
                      </span>
                    </Badge>
                  </div>
                  {(vmName || vmVendor) && (
                    <div className="font-mono text-3xs text-muted-foreground break-all">
                      {[vmName, vmVendor].filter(Boolean).join(' · ')}
                    </div>
                  )}
                  {startTimeDisplay && (
                    <div className="font-mono text-3xs text-muted-foreground">
                      {startTimeDisplay}
                    </div>
                  )}
                </div>
                <ScrollArea
                  variant="compact"
                  className="max-h-72"
                  viewportClassName="flex flex-col gap-2 p-1"
                >
                  {capSummary.items.map((item) => {
                    const meta = CAPABILITY_I18N[item.key];
                    const statusLabel = item.inverted
                      ? item.ok
                        ? t('ji.capabilities_unrestricted')
                        : t('ji.capabilities_restricted')
                      : item.ok
                        ? t('ji.capabilities_ok')
                        : t('ji.capabilities_unavailable');
                    return (
                      <div
                        key={item.key}
                        className="flex items-start justify-between gap-2 rounded-md border border-border/60 bg-background p-2"
                      >
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <span className="text-2xs font-medium text-foreground">
                            {t(meta.labelKey)}
                          </span>
                          <span className="text-3xs text-muted-foreground">{t(meta.descKey)}</span>
                        </div>
                        <Badge
                          variant={item.ok ? 'success' : item.inverted ? 'warning' : 'secondary'}
                          className="text-3xs"
                        >
                          <HugeiconsIcon
                            icon={item.ok ? CheckmarkCircle02Icon : ShieldAlertIcon}
                            strokeWidth={2}
                          />
                          <span>{statusLabel}</span>
                        </Badge>
                      </div>
                    );
                  })}
                </ScrollArea>
              </div>
            </PopoverContent>
          </Popover>

          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ji-probe-btn"
            disabled={liveDisabled || probing}
            onClick={onProbe}
          >
            {probing ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{probing ? t('ji.probing') : t('ji.probe_btn')}</span>
          </Button>

          <Button
            type="button"
            size="sm"
            variant={historyOpen ? 'secondary' : 'outline'}
            aria-expanded={historyOpen}
            data-testid="ji-history-drawer-btn"
            onClick={onToggleHistory}
          >
            {isRunning ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={HistoryIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('ji.history_title')}</span>
            <Badge variant="secondary" className="font-mono text-3xs">
              <span className="truncate">{historyCount}</span>
            </Badge>
          </Button>
        </div>
      </div>

      {/* Row 2: 4-view primary segmented navigation */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
        <SegmentedControl
          size="sm"
          value={activeView}
          onValueChange={(next) => {
            if (next === 'classes' || next === 'objects' || next === 'threads' || next === 'heap') {
              onSelectView(next);
            }
          }}
          aria-label={t('ji.title')}
        >
          {NAV_ITEMS.map((item) => (
            <SegmentedControlItem
              key={item.id}
              value={item.id}
              data-testid={`java-inspector-nav-${item.id}`}
              aria-current={activeView === item.id ? 'page' : undefined}
            >
              <HugeiconsIcon icon={item.icon} strokeWidth={2} />
              <span>{t(item.labelKey)}</span>
            </SegmentedControlItem>
          ))}
        </SegmentedControl>
      </div>

      {offlineCachedMode && (
        <div
          data-testid="ji-offline-banner"
          className="flex items-center gap-2 rounded-md border border-status-warn-border bg-status-warn-subtle px-3 py-2 text-xs text-status-warn-fg"
        >
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
          <span>{t('ji.offline_banner')}</span>
        </div>
      )}
    </section>
  );
};
