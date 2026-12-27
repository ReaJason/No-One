import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, CpuIcon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { HostRecognitionPopover } from '@/components/proc-net/HostRecognitionPopover';
import type { SnapshotMeta } from '@/components/proc-net/procNetHelpers';
import {
  formatCompactSnapshotTime,
  type ProcNetLayoutMode,
} from '@/components/proc-net/procNetState';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { ProcessListAnalysis, SignatureCategory } from '@/lib/process/processSignatures';
import { formatLocalDateTime } from '@/lib/time';
import type { ProcNetHistoryEntry, ProcNetMode } from '@/types';

interface ProcNetHeaderProps {
  hasProcesses: boolean;
  hostAnalysis: ProcessListAnalysis;
  activeKeyFindingCategories: readonly SignatureCategory[];
  metaSummaryText: string;
  profileExpanded: boolean;
  helpPopoverOpen: boolean;
  onProfileOpenChange: (expanded: boolean) => void;
  onHelpOpenChange: (open: boolean) => void;
  onSelectSoftware: (processName: string) => void;
  onOpenTagSettings?: () => void;
  meta: SnapshotMeta | null;
  warningsDismissed: boolean;
  onReopenWarnings: () => void;
  effectiveLayout: ProcNetLayoutMode;
  isCompactContainer: boolean;
  onLayoutChange: (mode: ProcNetLayoutMode) => void;
  history: ProcNetHistoryEntry[];
  selectedHistoryId: string;
  onSelectHistoryEntry: (entry: ProcNetHistoryEntry) => void;
  previousHistoryEntry: ProcNetHistoryEntry | null;
  effectiveCompareWithPrevious: boolean;
  onToggleCompareWithPrevious: () => void;
  offlineCachedMode: boolean;
  loadingMode: ProcNetMode | null;
  showSpinner: boolean;
  onRefreshAll: () => void;
}

export const ProcNetHeader: React.FC<ProcNetHeaderProps> = ({
  hasProcesses,
  hostAnalysis,
  activeKeyFindingCategories,
  metaSummaryText,
  profileExpanded,
  helpPopoverOpen,
  onProfileOpenChange,
  onHelpOpenChange,
  onSelectSoftware,
  onOpenTagSettings,
  meta,
  warningsDismissed,
  onReopenWarnings,
  effectiveLayout,
  isCompactContainer,
  onLayoutChange,
  history,
  selectedHistoryId,
  onSelectHistoryEntry,
  previousHistoryEntry,
  effectiveCompareWithPrevious,
  onToggleCompareWithPrevious,
  offlineCachedMode,
  loadingMode,
  showSpinner,
  onRefreshAll,
}) => {
  const { t, locale } = useI18n();

  return (
    <ToolPageHeader
      icon={CpuIcon}
      title={t('procnet.title')}
      subtitle={t('procnet.subtitle')}
      badges={
        <>
          {hasProcesses && (
            <HostRecognitionPopover
              hostAnalysis={hostAnalysis}
              activeKeyFindingCategories={activeKeyFindingCategories}
              metaSummary={metaSummaryText}
              profileOpen={profileExpanded}
              helpOpen={helpPopoverOpen}
              locale={locale}
              t={t}
              onProfileOpenChange={onProfileOpenChange}
              onHelpOpenChange={onHelpOpenChange}
              onSelectSoftware={onSelectSoftware}
              onOpenTagSettings={onOpenTagSettings}
            />
          )}
          {meta && meta.warnings.length > 0 && warningsDismissed && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="procnet-warnings-reopen-btn"
              onClick={onReopenWarnings}
              className="shrink-0 border-status-warn-border bg-status-warn-subtle whitespace-nowrap text-status-warn-fg hover:bg-status-warn-subtle"
            >
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <span>{t('procnet.warn_reopen_badge', { count: meta.warnings.length })}</span>
            </Button>
          )}
        </>
      }
      actions={
        <>
          <SegmentedControl
            aria-label={t('procnet.layout_aria')}
            data-testid="procnet-layout-switcher"
            value={effectiveLayout}
            onValueChange={onLayoutChange}
            size="sm"
          >
            {(
              (isCompactContainer
                ? ['proc', 'port']
                : ['split', 'proc', 'port']) as ProcNetLayoutMode[]
            ).map((mode) => (
              <SegmentedControlItem
                key={mode}
                value={mode}
                data-testid={`procnet-layout-${mode}-btn`}
              >
                {mode === 'split'
                  ? t('procnet.layout_split')
                  : mode === 'proc'
                    ? t('procnet.layout_procs')
                    : t('procnet.layout_ports')}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
          {history.length > 0 && (
            <div className="flex items-center gap-2" data-testid="procnet-history-bar">
              <NativeSelect
                size="sm"
                aria-label={t('procnet.history_title')}
                data-testid="procnet-history-select"
                className="max-w-[210px]"
                value={selectedHistoryId}
                onChange={(e) => {
                  const found = history.find((item) => item.id === e.target.value);
                  if (found) onSelectHistoryEntry(found);
                }}
              >
                {history.map((item) => (
                  <NativeSelectOption key={item.id} value={item.id}>
                    {item.error_message
                      ? t('procnet.history_error_item', {
                          time: formatCompactSnapshotTime(item.created_at),
                        })
                      : t('procnet.history_item_compact', {
                          time: formatCompactSnapshotTime(item.created_at),
                          procs: item.process_count,
                          ports: item.port_count,
                        })}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {previousHistoryEntry && (
                <TooltipLabel
                  content={`${t('procnet.diff_compare_tooltip', {
                    time: formatLocalDateTime(previousHistoryEntry.created_at),
                  })} (C)`}
                >
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    aria-pressed={effectiveCompareWithPrevious}
                    data-testid="procnet-diff-toggle-btn"
                    className={cn(
                      'shrink-0 whitespace-nowrap',
                      effectiveCompareWithPrevious &&
                        'border-status-info-border bg-status-info-subtle font-semibold text-status-info-fg hover:bg-status-info-subtle'
                    )}
                    onClick={onToggleCompareWithPrevious}
                  >
                    <span>{t('procnet.diff_compare')}</span>
                  </Button>
                </TooltipLabel>
              )}
            </div>
          )}
          <TooltipLabel content={offlineCachedMode ? t('procnet.offline') : ''}>
            <span className="inline-flex">
              <Button
                type="button"
                size="sm"
                variant={offlineCachedMode ? 'ghost' : 'default'}
                disabled={offlineCachedMode || loadingMode !== null}
                onClick={onRefreshAll}
                data-testid="procnet-refresh-all-btn"
                className={cn(
                  'shrink-0 whitespace-nowrap',
                  offlineCachedMode && 'border border-border/60 disabled:opacity-45'
                )}
              >
                {showSpinner && loadingMode === 'all' ? (
                  <Spinner className="size-4" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                )}
                <span>
                  {loadingMode === 'all' ? t('procnet.scanning') : t('procnet.refresh_all')}
                </span>
              </Button>
            </span>
          </TooltipLabel>
        </>
      }
    />
  );
};
