import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, AppWindowIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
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
    <div className="flex flex-col gap-2.5" data-testid="sites-summary-bar">
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          {metrics.map((metric) => {
            const active = statusFilter === metric.id;
            return (
              <Button
                key={metric.id}
                type="button"
                size="xs"
                variant="outline"
                data-testid={`sites-filter-${metric.id}`}
                aria-pressed={active}
                onClick={() => onChangeStatusFilter(metric.id)}
                className={cn(
                  'gap-1.5',
                  active
                    ? 'border-primary/40 bg-primary/10 text-foreground hover:bg-primary/15 dark:border-primary/50 dark:bg-primary/15 dark:hover:bg-primary/20'
                    : 'font-normal text-muted-foreground hover:text-foreground'
                )}
              >
                {metric.dotClass && (
                  <span
                    aria-hidden="true"
                    className={cn('size-1.5 shrink-0 rounded-full', metric.dotClass)}
                  />
                )}
                <span>{metric.label}</span>
                <span className="font-mono text-[10px] tabular-nums opacity-75">
                  {metric.count}
                </span>
              </Button>
            );
          })}
        </div>

        {counts.attention > 0 && (
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="sites-filter-attention"
            aria-pressed={statusFilter === 'attention'}
            onClick={() =>
              onChangeStatusFilter(statusFilter === 'attention' ? 'all' : 'attention')
            }
            className={cn(
              'ml-auto gap-1.5 text-status-warn hover:text-status-warn',
              statusFilter === 'attention'
                ? 'border-status-warn bg-status-warn/15 hover:bg-status-warn/20 dark:border-status-warn dark:bg-status-warn/20 dark:hover:bg-status-warn/25'
                : 'border-status-warn/40 bg-status-warn/8 font-normal hover:bg-status-warn/15 dark:border-status-warn/40 dark:bg-status-warn/10 dark:hover:bg-status-warn/18'
            )}
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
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
          </Button>
        )}
      </div>

      {openSites.length > 0 && (
        <div
          className="flex flex-wrap items-center gap-1.5 rounded-md border border-border/70 bg-muted/20 px-2.5 py-1.5 text-xs"
          data-testid="sites-active-windows-bar"
        >
          <span className="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground">
            <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} className="size-3.5" />
            {t('sites.active_windows_label')}:
          </span>
          {openSites.map((st) => (
            <button
              key={st.id}
              type="button"
              onClick={() => onFocusSite(st)}
              className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm border border-border bg-background px-2 py-0.5 text-[11px] font-medium text-foreground transition-colors hover:border-primary/40 hover:text-primary"
            >
              <span aria-hidden="true" className="size-1.5 rounded-full bg-sidebar-primary" />
              <span className="max-w-36 truncate">{st.name}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
};
