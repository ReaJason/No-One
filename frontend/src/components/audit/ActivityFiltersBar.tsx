import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Search01Icon } from '@hugeicons/core-free-icons';

import {
  ACTION_CATEGORY_OPTIONS,
  type TimeRangePreset,
} from '@/components/audit/auditMeta';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select';
import { useI18n } from '@/lib/i18n';
import type { Site } from '@/types';

export interface ActivityFilterState {
  actor: string;
  siteId: string;
  decision: string;
  action: string;
  requestId: string;
  highRiskOnly: boolean;
  timeRange: TimeRangePreset;
  customFrom: string;
  customTo: string;
}

interface Props {
  filters: ActivityFilterState;
  sites: Site[];
  specificActions: string[];
  hasFilters: boolean;
  loading: boolean;
  timeRangeInvalid: boolean;
  onRequestIdChange: (value: string) => void;
  onRequestIdCommit: (value: string) => void;
  onHighRiskOnlyChange: (value: boolean) => void;
  onTimeRangeChange: (value: TimeRangePreset) => void;
  onCustomFromChange: (value: string) => void;
  onCustomToChange: (value: string) => void;
  onApplyCustomRange: () => void;
  onActionChange: (value: string) => void;
  onActorChange: (value: string) => void;
  onSiteChange: (value: string) => void;
  onDecisionChange: (value: string) => void;
  onReset: () => void;
}

export const ActivityFiltersBar: React.FC<Props> = ({
  filters,
  sites,
  specificActions,
  hasFilters,
  loading,
  timeRangeInvalid,
  onRequestIdChange,
  onRequestIdCommit,
  onHighRiskOnlyChange,
  onTimeRangeChange,
  onCustomFromChange,
  onCustomToChange,
  onApplyCustomRange,
  onActionChange,
  onActorChange,
  onSiteChange,
  onDecisionChange,
  onReset,
}) => {
  const { t } = useI18n();

  return (
    <div className="flex flex-col gap-2" data-testid="activity-filters">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-48 flex-1 sm:max-w-64">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            value={filters.requestId}
            placeholder={t('local.search_audit_placeholder')}
            data-testid="activity-request-id-filter"
            className="h-7 pl-8 pr-7 font-mono text-xs"
            onChange={(e) => onRequestIdChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                onRequestIdCommit(filters.requestId);
              }
            }}
          />
          {filters.requestId && (
            <button
              type="button"
              aria-label={t('common.clear')}
              className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
              onClick={() => onRequestIdCommit('')}
            >
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3.5" />
            </button>
          )}
        </div>

        <NativeSelect
          size="sm"
          className="w-36"
          data-testid="activity-time-range-filter"
          value={filters.timeRange}
          onChange={(e) => onTimeRangeChange(e.target.value as TimeRangePreset)}
        >
          <NativeSelectOption value="all">{t('local.time_all')}</NativeSelectOption>
          <NativeSelectOption value="15m">{t('local.time_15m')}</NativeSelectOption>
          <NativeSelectOption value="1h">{t('local.time_1h')}</NativeSelectOption>
          <NativeSelectOption value="24h">{t('local.time_24h')}</NativeSelectOption>
          <NativeSelectOption value="7d">{t('local.time_7d')}</NativeSelectOption>
          <NativeSelectOption value="custom">{t('local.time_custom')}</NativeSelectOption>
        </NativeSelect>

        <NativeSelect
          size="sm"
          className="w-48"
          data-testid="activity-action-filter"
          value={filters.action}
          onChange={(e) => onActionChange(e.target.value)}
        >
          <NativeSelectOption value="">{t('local.all_actions')}</NativeSelectOption>
          <NativeSelectOptGroup label={t('local.action_group_category')}>
            {ACTION_CATEGORY_OPTIONS.map((opt) => (
              <NativeSelectOption key={opt.value} value={opt.value}>
                {t(opt.labelKey)}
              </NativeSelectOption>
            ))}
          </NativeSelectOptGroup>
          <NativeSelectOptGroup label={t('local.action_group_specific')}>
            {specificActions.map((act) => (
              <NativeSelectOption key={act} value={act}>
                {act}
              </NativeSelectOption>
            ))}
          </NativeSelectOptGroup>
        </NativeSelect>

        <NativeSelect
          size="sm"
          className="w-32"
          data-testid="activity-actor-filter"
          value={filters.actor}
          onChange={(e) => onActorChange(e.target.value)}
        >
          <NativeSelectOption value="">{t('local.all_actors')}</NativeSelectOption>
          <NativeSelectOption value="admin">admin</NativeSelectOption>
          <NativeSelectOption value="mcp">mcp</NativeSelectOption>
        </NativeSelect>

        {sites.length > 0 && (
          <NativeSelect
            size="sm"
            className="w-40"
            data-testid="activity-site-filter"
            value={filters.siteId}
            onChange={(e) => onSiteChange(e.target.value)}
          >
            <NativeSelectOption value="">{t('local.all_sites')}</NativeSelectOption>
            {sites.map((st) => (
              <NativeSelectOption key={st.id} value={st.id}>
                {st.name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        )}

        <NativeSelect
          size="sm"
          className="w-32"
          data-testid="activity-decision-filter"
          value={filters.decision}
          onChange={(e) => onDecisionChange(e.target.value)}
        >
          <NativeSelectOption value="">{t('local.all_decisions')}</NativeSelectOption>
          <NativeSelectOption value="allow">{t('local.allow')}</NativeSelectOption>
          <NativeSelectOption value="deny">{t('local.deny')}</NativeSelectOption>
        </NativeSelect>

        <Button
          type="button"
          size="sm"
          variant={filters.highRiskOnly ? 'destructive' : 'outline'}
          data-testid="activity-high-risk-filter"
          onClick={() => onHighRiskOnlyChange(!filters.highRiskOnly)}
        >
          {t('local.only_high_risk')}
        </Button>

        {hasFilters && (
          <Button
            size="xs"
            variant="ghost"
            data-testid="activity-reset-filters"
            onClick={onReset}
          >
            {t('common.reset_filters')}
          </Button>
        )}
      </div>

      {filters.timeRange === 'custom' && (
        <div
          className="flex flex-wrap items-center gap-2 rounded-md border border-border/60 bg-muted/20 px-3 py-2"
          data-testid="activity-custom-time-range"
        >
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <span>{t('local.time_from')}</span>
            <Input
              type="datetime-local"
              value={filters.customFrom}
              data-testid="activity-from-input"
              className="h-7 w-48 font-mono text-xs"
              onChange={(e) => onCustomFromChange(e.target.value)}
            />
          </label>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <span>{t('local.time_to')}</span>
            <Input
              type="datetime-local"
              value={filters.customTo}
              data-testid="activity-to-input"
              className="h-7 w-48 font-mono text-xs"
              onChange={(e) => onCustomToChange(e.target.value)}
            />
          </label>
          <Button
            size="xs"
            variant="secondary"
            data-testid="activity-apply-time-range"
            disabled={loading || timeRangeInvalid}
            onClick={onApplyCustomRange}
          >
            {t('common.apply')}
          </Button>
          {timeRangeInvalid && (
            <span className="text-xs text-destructive">{t('local.time_range_invalid')}</span>
          )}
        </div>
      )}
    </div>
  );
};
