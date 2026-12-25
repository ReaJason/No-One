import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowTurnBackwardIcon,
  Cancel01Icon,
  HistoryIcon,
  InformationCircleIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { PluginLiveRunStatus, PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import type { PluginRunLogEntry } from '@/types';

export type WorkbenchIcon = React.ComponentProps<typeof HugeiconsIcon>['icon'];

export interface JavaWorkbenchNavTab<T extends string = string> {
  id: T;
  label: string;
  icon?: WorkbenchIcon;
  badge?: string | number;
  testId?: string;
}

export interface JavaWorkbenchSummaryPill {
  id: string;
  label: string;
  variant?: 'default' | 'secondary' | 'outline' | 'destructive';
  mono?: boolean;
  testId?: string;
}

export interface JavaWorkbenchHistoryFilterOption {
  value: string;
  label: string;
}

export interface JavaWorkbenchHistoryItem {
  id: string;
  createdAt: string;
  status: string;
  panel: string;
  action: string;
  sourceLabel?: string;
  sourceVariant?: 'default' | 'secondary' | 'outline';
  summary: string;
  pluginId?: string;
  layerId?: string;
  runId?: string;
  hostId?: string;
  durationMs: number;
  cacheHit?: boolean;
  truncated?: boolean;
  errorCode?: string;
  errorMessage?: string;
  logs?: PluginRunLogEntry[];
  request?: unknown;
  response?: unknown;
  canRefill?: boolean;
}

export interface JavaWorkbenchActiveRunLogs {
  logs: PluginRunLogEntry[];
  status?: string;
  runId?: string;
}

export interface JavaWorkbenchShellLabels {
  detailsBtn: string;
  detailsTitle: string;
  probeBtn: string;
  probingBtn: string;
  historyBtn: string;
  historyDrawerTitle: string;
  historyClose: string;
  historyRefresh: string;
  historyReadonlyNote: string;
  historyEmpty: string;
  historyRefillBtn: string;
  historyTabTimeline: string;
  historyTabActiveLogs: string;
  historyRequestJson: string;
  historyResponseJson: string;
  historyNoActiveLogs: string;
  cacheHitLabel: string;
  cacheMissLabel: string;
  truncatedLabel: string;
  offlineBanner: string;
  dismissError: string;
}

export interface JavaWorkbenchShellProps<TabId extends string = string> {
  testId?: string;
  title: string;
  summaryPills: JavaWorkbenchSummaryPill[];
  detailsContent: React.ReactNode;
  detailsTestId?: string;
  probing?: boolean;
  probeDisabled?: boolean;
  onProbe: () => void;
  probeTestId?: string;
  tabs: JavaWorkbenchNavTab<TabId>[];
  activeTab: TabId;
  onTabChange: (tab: TabId) => void;
  navRightSlot?: React.ReactNode;
  offlineCachedMode?: boolean;
  offlineBannerTestId?: string;
  errorBanner?: string | null;
  errorBannerTestId?: string;
  onDismissError?: () => void;
  liveRun?: { pluginId: string; startedAtMs: number } | null;
  historyOpen: boolean;
  onHistoryOpenChange: (open: boolean) => void;
  historyToggleTestId?: string;
  historyPanelTestId?: string;
  historyListTestId?: string;
  historyDetailTestId?: string;
  historyItems: JavaWorkbenchHistoryItem[];
  historyLoading?: boolean;
  historyFilter?: string;
  historyFilters?: JavaWorkbenchHistoryFilterOption[];
  onHistoryFilterChange?: (next: string) => void;
  onRefreshHistory?: () => void;
  selectedHistoryId?: string | null;
  onSelectHistoryId?: (id: string) => void;
  onRefillHistoryItem?: (item: JavaWorkbenchHistoryItem) => void;
  activeRunLogs?: JavaWorkbenchActiveRunLogs | null;
  footerStrip?: React.ReactNode;
  labels: JavaWorkbenchShellLabels;
  children: React.ReactNode;
}

export function JavaWorkbenchShell<TabId extends string = string>({
  testId,
  title,
  summaryPills,
  detailsContent,
  detailsTestId,
  probing = false,
  probeDisabled = false,
  onProbe,
  probeTestId,
  tabs,
  activeTab,
  onTabChange,
  navRightSlot,
  offlineCachedMode = false,
  offlineBannerTestId,
  errorBanner,
  errorBannerTestId,
  onDismissError,
  liveRun,
  historyOpen,
  onHistoryOpenChange,
  historyToggleTestId,
  historyPanelTestId,
  historyListTestId,
  historyDetailTestId,
  historyItems,
  historyLoading = false,
  historyFilter = 'all',
  historyFilters,
  onHistoryFilterChange,
  onRefreshHistory,
  selectedHistoryId,
  onSelectHistoryId,
  onRefillHistoryItem,
  activeRunLogs,
  footerStrip,
  labels,
  children,
}: JavaWorkbenchShellProps<TabId>) {
  const [drawerTab, setDrawerTab] = useState<'timeline' | 'active_logs'>('timeline');
  const [internalSelectedId, setInternalSelectedId] = useState<string | null>(null);

  const effectiveSelectedId = selectedHistoryId ?? internalSelectedId;
  const selectedItem = useMemo(
    () => historyItems.find((item) => item.id === effectiveSelectedId) ?? historyItems[0] ?? null,
    [effectiveSelectedId, historyItems]
  );

  const handleSelectItem = (id: string) => {
    setInternalSelectedId(id);
    onSelectHistoryId?.(id);
  };

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col gap-3 p-4" data-testid={testId}>
      {/* Top Single-Line Runtime Summary Bar + Segmented Main View Navigation */}
      <section className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <h2 className="shrink-0 text-sm font-semibold text-foreground">{title}</h2>
            <div className="flex min-w-0 flex-wrap items-center gap-1">
              {summaryPills.map((pill) => (
                <Badge
                  key={pill.id}
                  variant={pill.variant ?? 'outline'}
                  className={cn('text-2xs', pill.mono && 'font-mono')}
                  data-testid={pill.testId}
                >
                  <span className="truncate">{pill.label}</span>
                </Badge>
              ))}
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
                    data-testid={detailsTestId ?? 'java-workbench-details-btn'}
                  />
                }
              >
                <HugeiconsIcon
                  icon={InformationCircleIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
                {labels.detailsBtn}
              </PopoverTrigger>
              <PopoverContent align="end" size="sm" className="w-96 max-w-screen">
                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2 border-b border-border pb-2">
                    <span className="text-xs font-semibold text-foreground">
                      {labels.detailsTitle}
                    </span>
                  </div>
                  <ScrollArea
                    variant="compact"
                    className="max-h-80"
                    viewportClassName="flex flex-col gap-2 p-1"
                  >
                    {detailsContent}
                  </ScrollArea>
                </div>
              </PopoverContent>
            </Popover>

            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={probeDisabled}
              onClick={onProbe}
              data-testid={probeTestId}
            >
              {probing ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              {probing ? labels.probingBtn : labels.probeBtn}
            </Button>

            <Button
              type="button"
              size="sm"
              variant={historyOpen ? 'secondary' : 'outline'}
              aria-expanded={historyOpen}
              onClick={() => onHistoryOpenChange(!historyOpen)}
              data-testid={historyToggleTestId ?? 'java-workbench-history-toggle'}
            >
              <HugeiconsIcon icon={HistoryIcon} strokeWidth={2} data-icon="inline-start" />
              <span>{labels.historyBtn}</span>
              <Badge variant="secondary" className="font-mono text-3xs">
                <span className="truncate">{historyItems.length}</span>
              </Badge>
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
          <SegmentedControl size="sm" value={activeTab} onValueChange={onTabChange}>
            {tabs.map((tab) => {
              const active = tab.id === activeTab;
              return (
                <SegmentedControlItem
                  key={tab.id}
                  value={tab.id}
                  data-testid={tab.testId}
                  aria-current={active ? 'page' : undefined}
                >
                  {tab.icon && <HugeiconsIcon icon={tab.icon} strokeWidth={2} />}
                  <span>{tab.label}</span>
                  {tab.badge !== undefined && tab.badge !== '' && (
                    <Badge variant="secondary" className="font-mono text-3xs">
                      <span className="truncate">{String(tab.badge)}</span>
                    </Badge>
                  )}
                </SegmentedControlItem>
              );
            })}
          </SegmentedControl>
          {navRightSlot && <div className="flex items-center gap-2">{navRightSlot}</div>}
        </div>

        {offlineCachedMode && (
          <div
            data-testid={offlineBannerTestId}
            className="flex items-center gap-2 rounded-md border border-status-warn-border bg-status-warn-subtle px-3 py-2 text-xs text-status-warn-fg"
          >
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
            <span>{labels.offlineBanner}</span>
          </div>
        )}
      </section>

      {errorBanner && (
        <div
          role="alert"
          data-testid={errorBannerTestId}
          className="flex items-start justify-between gap-2 rounded-lg border border-status-danger-border bg-status-danger-subtle px-3 py-2 text-xs text-status-danger-fg"
        >
          <span className="min-w-0 flex-1 break-words">{errorBanner}</span>
          {onDismissError && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={labels.dismissError}
              onClick={onDismissError}
              className="shrink-0"
            >
              {labels.dismissError}
            </Button>
          )}
        </div>
      )}

      {/* Full-width Main Content + Right Collapsible History & Run Logs Drawer */}
      <div className="flex min-h-0 flex-1 gap-3">
        <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-3">
          {liveRun && (
            <PluginLiveRunStatus pluginId={liveRun.pluginId} startedAtMs={liveRun.startedAtMs} />
          )}

          <ScrollArea
            className="min-h-0 min-w-0 flex-1"
            viewportClassName="flex flex-col gap-3 pb-4 pr-4"
          >
            {children}
            {footerStrip}
          </ScrollArea>
        </div>

        {historyOpen && (
          <aside
            aria-label={labels.historyDrawerTitle}
            data-testid={historyPanelTestId ?? 'java-workbench-history-drawer'}
            className="flex min-h-0 w-96 shrink-0 flex-col gap-2 rounded-xl border border-border bg-card p-3"
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2">
                <HugeiconsIcon
                  icon={HistoryIcon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-muted-foreground"
                />
                <h3 className="truncate text-xs font-semibold text-foreground">
                  {labels.historyDrawerTitle}
                </h3>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                {onRefreshHistory && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={historyLoading}
                    onClick={onRefreshHistory}
                  >
                    {labels.historyRefresh}
                  </Button>
                )}
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={labels.historyClose}
                  onClick={() => onHistoryOpenChange(false)}
                >
                  <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                </Button>
              </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2">
              <SegmentedControl
                size="sm"
                value={drawerTab}
                onValueChange={(v) =>
                  setDrawerTab(v === 'active_logs' ? 'active_logs' : 'timeline')
                }
              >
                <SegmentedControlItem value="timeline">
                  {labels.historyTabTimeline}
                </SegmentedControlItem>
                <SegmentedControlItem value="active_logs">
                  {labels.historyTabActiveLogs}
                </SegmentedControlItem>
              </SegmentedControl>

              {drawerTab === 'timeline' && historyFilters && onHistoryFilterChange && (
                <NativeSelect
                  size="sm"
                  className="w-32"
                  aria-label={labels.historyTabTimeline}
                  value={historyFilter}
                  onChange={(e) => onHistoryFilterChange(e.target.value)}
                >
                  {historyFilters.map((opt) => (
                    <NativeSelectOption key={opt.value} value={opt.value}>
                      {opt.label}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              )}
            </div>

            <p className="text-3xs text-muted-foreground">{labels.historyReadonlyNote}</p>

            {drawerTab === 'active_logs' ? (
              <ScrollArea
                variant="compact"
                className="min-h-0 flex-1"
                viewportClassName="flex flex-col gap-2 p-1"
              >
                {activeRunLogs && activeRunLogs.logs.length > 0 ? (
                  <PluginRunLogPanel
                    logs={activeRunLogs.logs}
                    status={activeRunLogs.status}
                    runId={activeRunLogs.runId}
                  />
                ) : (
                  <p className="py-6 text-center text-xs text-muted-foreground">
                    {labels.historyNoActiveLogs}
                  </p>
                )}
              </ScrollArea>
            ) : historyItems.length === 0 ? (
              <p className="py-6 text-center text-xs text-muted-foreground">
                {labels.historyEmpty}
              </p>
            ) : (
              <div className="flex min-h-0 flex-1 flex-col gap-2">
                <ScrollArea
                  variant="compact"
                  className="min-h-0 flex-1 rounded-lg border border-border/60"
                  viewportClassName="p-2"
                >
                  <ul className="flex flex-col gap-2" data-testid={historyListTestId}>
                    {historyItems.map((item) => {
                      const isSel = selectedItem?.id === item.id;
                      const isOk = item.status === 'ok' || item.status === 'success';
                      return (
                        <li key={item.id}>
                          <button
                            type="button"
                            onClick={() => handleSelectItem(item.id)}
                            className={cn(
                              'flex w-full flex-col gap-1 rounded-lg border p-2 text-start text-xs transition-colors',
                              isSel
                                ? 'border-primary bg-primary/5'
                                : 'border-border bg-background hover:bg-muted/40'
                            )}
                          >
                            <div className="flex flex-wrap items-center justify-between gap-1">
                              <div className="flex flex-wrap items-center gap-1">
                                <Badge variant={isOk ? 'secondary' : 'destructive'}>
                                  <span className="truncate">{item.status}</span>
                                </Badge>
                                <Badge variant="outline" className="font-mono text-3xs">
                                  <span className="truncate">
                                    {item.panel}:{item.action}
                                  </span>
                                </Badge>
                                {item.sourceLabel && (
                                  <Badge
                                    variant={item.sourceVariant ?? 'outline'}
                                    className="text-3xs"
                                  >
                                    <span className="truncate">{item.sourceLabel}</span>
                                  </Badge>
                                )}
                              </div>
                              <span className="font-mono text-3xs tabular-nums text-muted-foreground">
                                {item.durationMs}ms
                              </span>
                            </div>
                            <span className="truncate font-mono text-2xs text-foreground">
                              {item.summary}
                            </span>
                            <div className="flex items-center justify-between gap-2 font-mono text-3xs text-muted-foreground">
                              <span className="truncate">{item.createdAt}</span>
                              {item.cacheHit !== undefined && (
                                <span>
                                  {item.cacheHit ? labels.cacheHitLabel : labels.cacheMissLabel}
                                </span>
                              )}
                            </div>
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </ScrollArea>

                {selectedItem && (
                  <ScrollArea
                    variant="compact"
                    className="max-h-72 rounded-lg border border-border bg-muted/30"
                    viewportClassName="flex flex-col gap-2 p-2"
                  >
                    <div className="flex flex-col gap-2 text-xs" data-testid={historyDetailTestId}>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-wrap items-center gap-1">
                          <code className="truncate font-mono text-2xs font-semibold text-foreground">
                            {selectedItem.id}
                          </code>
                          {selectedItem.cacheHit !== undefined && (
                            <Badge variant="outline" className="font-mono text-3xs">
                              <span className="truncate">
                                {selectedItem.cacheHit
                                  ? labels.cacheHitLabel
                                  : labels.cacheMissLabel}
                              </span>
                            </Badge>
                          )}
                          {selectedItem.truncated && (
                            <Badge variant="destructive" className="text-3xs">
                              <span className="truncate">{labels.truncatedLabel}</span>
                            </Badge>
                          )}
                        </div>
                        {selectedItem.canRefill && onRefillHistoryItem && (
                          <Button
                            type="button"
                            size="xs"
                            variant="secondary"
                            data-testid="java-workbench-history-refill-btn"
                            onClick={() => onRefillHistoryItem(selectedItem)}
                          >
                            <HugeiconsIcon
                              icon={ArrowTurnBackwardIcon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {labels.historyRefillBtn}
                          </Button>
                        )}
                      </div>

                      {selectedItem.logs && selectedItem.logs.length > 0 && (
                        <PluginRunLogPanel
                          logs={selectedItem.logs}
                          status={
                            selectedItem.status === 'ok' || selectedItem.status === 'success'
                              ? 'success'
                              : 'error'
                          }
                          runId={selectedItem.runId}
                        />
                      )}

                      {selectedItem.request !== undefined && (
                        <details className="text-2xs text-muted-foreground">
                          <summary className="cursor-pointer select-none font-medium text-foreground">
                            {labels.historyRequestJson}
                          </summary>
                          <pre className="mt-1 whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-3xs text-foreground">
                            {JSON.stringify(selectedItem.request, null, 2)}
                          </pre>
                        </details>
                      )}

                      {selectedItem.response !== undefined && (
                        <details className="text-2xs text-muted-foreground">
                          <summary className="cursor-pointer select-none font-medium text-foreground">
                            {labels.historyResponseJson}
                          </summary>
                          <pre className="mt-1 whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-3xs text-foreground">
                            {JSON.stringify(selectedItem.response, null, 2)}
                          </pre>
                        </details>
                      )}
                    </div>
                  </ScrollArea>
                )}
              </div>
            )}
          </aside>
        )}
      </div>
    </div>
  );
}
