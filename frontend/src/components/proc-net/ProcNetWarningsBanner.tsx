import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { SnapshotMeta } from '@/components/proc-net/procNetHelpers';
import {
  describeCollectionWarning,
  type SnapshotDiffResult,
} from '@/components/proc-net/procNetState';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { ProcNetHistoryEntry } from '@/types';

interface ProcNetWarningsBannerProps {
  snapshotDiff: SnapshotDiffResult | null;
  previousHistoryEntry: ProcNetHistoryEntry | null;
  diffOnlyChanges: boolean;
  onToggleDiffOnlyChanges: () => void;
  meta: SnapshotMeta | null;
  warningsDismissed: boolean;
  warningsExpanded: boolean;
  unknownPidPortCount: number;
  effectiveOnlyUnknownPidPorts: boolean;
  onToggleUnknownPidPorts: () => void;
  onToggleWarningsExpanded: () => void;
  onDismissWarnings: () => void;
}

export const ProcNetWarningsBanner: React.FC<ProcNetWarningsBannerProps> = ({
  snapshotDiff,
  previousHistoryEntry,
  diffOnlyChanges,
  onToggleDiffOnlyChanges,
  meta,
  warningsDismissed,
  warningsExpanded,
  unknownPidPortCount,
  effectiveOnlyUnknownPidPorts,
  onToggleUnknownPidPorts,
  onToggleWarningsExpanded,
  onDismissWarnings,
}) => {
  const { t } = useI18n();

  return (
    <>
      {snapshotDiff && previousHistoryEntry && (
        <div
          className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-1 text-xs"
          data-testid="procnet-diff-banner"
        >
          <span className="font-mono text-foreground">
            {t('procnet.diff_banner', {
              time: formatLocalDateTime(previousHistoryEntry.created_at),
              addedProcs: snapshotDiff.addedProcessPids.size,
              exitedProcs: snapshotDiff.exitedProcesses.length,
              addedPorts: snapshotDiff.addedPortKeys.size,
              exitedPorts: snapshotDiff.exitedPorts.length,
            })}
          </span>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            aria-pressed={diffOnlyChanges}
            data-testid="procnet-diff-only-changes-btn"
            className={cn(
              'shrink-0 whitespace-nowrap',
              diffOnlyChanges &&
                'border border-status-info-border bg-status-info-subtle font-semibold text-status-info-fg hover:bg-status-info-subtle'
            )}
            onClick={onToggleDiffOnlyChanges}
          >
            {t('procnet.diff_only_changes')}
          </Button>
        </div>
      )}

      {meta?.truncated && (
        <Alert className="shrink-0 py-2">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4" />
          <AlertDescription>{t('procnet.truncated_banner')}</AlertDescription>
        </Alert>
      )}

      {meta &&
        meta.warnings.length > 0 &&
        !warningsDismissed &&
        (() => {
          const firstDetail = describeCollectionWarning(meta.warnings[0], t, unknownPidPortCount);
          return (
            <div
              role="status"
              className="flex shrink-0 flex-col gap-1 rounded-lg border border-status-warn-border bg-status-warn-subtle px-3 py-1 text-xs text-foreground"
              data-testid="procnet-warnings-alert"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  <HugeiconsIcon
                    icon={Alert02Icon}
                    strokeWidth={2}
                    className="size-4 shrink-0 text-status-warn-fg"
                  />
                  <span className="shrink-0 font-medium text-foreground">{firstDetail.title}</span>
                  {!warningsExpanded && (
                    <span className="min-w-0 truncate text-foreground/80">
                      {firstDetail.guidance}
                    </span>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  {firstDetail.hasUnknownPidAction && unknownPidPortCount > 0 && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      aria-pressed={effectiveOnlyUnknownPidPorts}
                      data-testid="procnet-warn-unknown-pid-btn"
                      className={cn(
                        'shrink-0 whitespace-nowrap',
                        effectiveOnlyUnknownPidPorts &&
                          'border-status-info-border bg-status-info-subtle font-semibold text-status-info-fg'
                      )}
                      onClick={onToggleUnknownPidPorts}
                    >
                      {t('procnet.warn_filter_unknown_pid', { count: unknownPidPortCount })}
                    </Button>
                  )}
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    aria-expanded={warningsExpanded}
                    data-testid="procnet-warnings-toggle-btn"
                    className="shrink-0 whitespace-nowrap"
                    onClick={onToggleWarningsExpanded}
                  >
                    {warningsExpanded
                      ? t('procnet.warn_toggle_hide')
                      : t('procnet.warn_toggle_details')}
                  </Button>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('procnet.warn_dismiss')}
                    title={t('procnet.warn_dismiss')}
                    data-testid="procnet-warnings-dismiss-btn"
                    onClick={onDismissWarnings}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                  </Button>
                </div>
              </div>
              {warningsExpanded && (
                <div className="flex flex-col gap-1 border-t border-status-warn/25 pt-1">
                  {meta.warnings.map((warning, idx) => {
                    const detail = describeCollectionWarning(warning, t, unknownPidPortCount);
                    return (
                      <div key={`${warning}-${idx}`} className="flex flex-col gap-0">
                        <div className="text-xs text-foreground/85">{detail.guidance}</div>
                        <div className="font-mono text-xs text-foreground/80">{detail.raw}</div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })()}
    </>
  );
};
