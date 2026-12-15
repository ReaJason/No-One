import React from 'react';
import { Radio as RadioPrimitive } from '@base-ui/react/radio';
import { RadioGroup as RadioGroupPrimitive } from '@base-ui/react/radio-group';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, AppWindowIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { TruncatedTooltip } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { Site } from '@/types';

export type SitesStatusFilter =
  | 'all'
  | 'active'
  | 'connected'
  | 'offline'
  | 'pending_deploy'
  | 'archived'
  | 'attention';

export interface SitesStatusCounts {
  all: number;
  active: number;
  connected: number;
  offline: number;
  pending_deploy: number;
  archived: number;
  attention: number;
  drift: number;
  rebind: number;
}

interface Props {
  counts: SitesStatusCounts;
  statusFilter: SitesStatusFilter;
  onChangeStatusFilter: (next: SitesStatusFilter) => void;
  openSites: Site[];
  onFocusSite: (site: Site) => void;
}

export const SitesSummaryBar: React.FC<Props> = ({
  counts,
  statusFilter,
  onChangeStatusFilter,
  openSites,
  onFocusSite,
}) => {
  const { t } = useI18n();

  const metrics: Array<{
    id: SitesStatusFilter;
    label: string;
    count: number;
    dotClass?: string;
  }> = [
    { id: 'all', label: t('sites.filter_all'), count: counts.all },
    {
      id: 'connected',
      label: t('sites.filter_connected'),
      count: counts.connected,
      dotClass: 'bg-status-ok',
    },
    {
      id: 'offline',
      label: t('sites.filter_offline'),
      count: counts.offline,
      dotClass: 'bg-destructive',
    },
    {
      id: 'pending_deploy',
      label: t('sites.filter_pending'),
      count: counts.pending_deploy,
      dotClass: 'bg-primary',
    },
    {
      id: 'archived',
      label: t('sites.filter_archived'),
      count: counts.archived,
      dotClass: 'bg-muted-foreground/40',
    },
  ];

  return (
    <div className="flex flex-col gap-3" data-testid="sites-summary-bar">
      <RadioGroupPrimitive
        value={statusFilter}
        onValueChange={(next) => onChangeStatusFilter(next as SitesStatusFilter)}
        aria-label={t('sites.filter_status_aria')}
        className="flex flex-wrap items-center gap-2"
      >
        {metrics.map((metric) => (
          <RadioPrimitive.Root
            key={metric.id}
            value={metric.id}
            data-slot="segmented-control-item"
            data-testid={`sites-filter-${metric.id}`}
            className={cn(
              'relative inline-flex h-6 cursor-pointer items-center justify-center gap-2 rounded-sm border border-border bg-background px-2 text-xs whitespace-nowrap transition-colors outline-none select-none after:absolute after:-inset-y-2 after:inset-x-0 hover:bg-muted hover:text-foreground focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50',
              'font-normal text-muted-foreground data-checked:border-primary/40 data-checked:bg-primary/10 data-checked:font-medium data-checked:text-foreground data-checked:hover:bg-primary/15 dark:data-checked:border-primary/50 dark:data-checked:bg-primary/15 dark:data-checked:hover:bg-primary/20'
            )}
          >
            {metric.dotClass && (
              <span
                aria-hidden="true"
                className={cn('size-1.5 shrink-0 rounded-full', metric.dotClass)}
              />
            )}
            <span>{metric.label}</span>
            <span className="font-mono text-[10px] tabular-nums opacity-75">{metric.count}</span>
          </RadioPrimitive.Root>
        ))}

        {counts.attention > 0 && (
          <RadioPrimitive.Root
            value="attention"
            data-slot="segmented-control-item"
            data-testid="sites-filter-attention"
            className={cn(
              'relative ml-auto inline-flex h-6 cursor-pointer items-center justify-center gap-2 rounded-sm border px-2 text-xs whitespace-nowrap text-status-warn transition-colors outline-none select-none after:absolute after:-inset-y-2 after:inset-x-0 hover:text-status-warn focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50',
              'border-status-warn/40 bg-status-warn/8 font-normal hover:bg-status-warn/15 data-checked:border-status-warn data-checked:bg-status-warn/15 data-checked:font-medium data-checked:hover:bg-status-warn/20 dark:bg-status-warn/10 dark:hover:bg-status-warn/18 dark:data-checked:border-status-warn dark:data-checked:bg-status-warn/20 dark:data-checked:hover:bg-status-warn/25'
            )}
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3.5 shrink-0" />
            <span>{t('sites.summary_attention')}</span>
            <span className="font-mono text-[10px] tabular-nums opacity-85">
              {counts.attention}
            </span>
            {counts.drift > 0 && (
              <span className="hidden text-[10px] opacity-85 sm:inline">
                · {t('sites.summary_drift', { count: counts.drift })}
              </span>
            )}
            {counts.rebind > 0 && (
              <span className="hidden text-[10px] opacity-85 sm:inline">
                · {t('sites.summary_rebind', { count: counts.rebind })}
              </span>
            )}
          </RadioPrimitive.Root>
        )}
      </RadioGroupPrimitive>

      {openSites.length > 0 && (
        <div
          className="flex flex-wrap items-center gap-2 rounded-lg border border-border/70 bg-muted/20 p-2 text-xs"
          data-testid="sites-active-windows-bar"
        >
          <span className="inline-flex items-center gap-2 text-[11px] text-muted-foreground">
            <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} className="size-3.5" />
            {t('sites.active_windows_label')}:
          </span>
          {openSites.map((st) => (
            <button
              key={st.id}
              type="button"
              onClick={() => onFocusSite(st)}
              className="inline-flex cursor-pointer items-center gap-2 rounded-sm border border-border bg-background px-2 py-1 text-[11px] font-medium text-foreground transition-colors hover:border-primary/40 hover:text-primary"
            >
              <span
                aria-hidden="true"
                className="size-1.5 shrink-0 rounded-full bg-sidebar-primary"
              />
              <TruncatedTooltip focusable={false} className="max-w-36" content={st.name}>
                {st.name}
              </TruncatedTooltip>
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
