import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Search01Icon } from '@hugeicons/core-free-icons';

import { formatAuditActionLabel, formatAuditActorLabel } from '@/components/audit/auditLabels';
import { ACTION_CATEGORY_OPTIONS, type TimeRangePreset } from '@/components/audit/auditMeta';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  useComboboxAnchor,
} from '@/components/ui/combobox';
import { Field, FieldError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { TruncatedTooltip } from '@/components/ui/tooltip';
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
  const actionAnchor = useComboboxAnchor();
  const [appliedCustomBounds, setAppliedCustomBounds] = useState<{ from: string; to: string }>({
    from: filters.customFrom,
    to: filters.customTo,
  });

  useEffect(() => {
    if (filters.timeRange !== 'custom') {
      setAppliedCustomBounds({ from: filters.customFrom, to: filters.customTo });
    }
  }, [filters.timeRange, filters.customFrom, filters.customTo]);

  const hasUnappliedCustomRange =
    filters.timeRange === 'custom' &&
    !timeRangeInvalid &&
    (filters.customFrom !== appliedCustomBounds.from ||
      filters.customTo !== appliedCustomBounds.to);

  const actionMeta = useMemo(() => {
    const items: string[] = [''];
    const labels = new Map<string, string>([['', t('local.all_actions')]]);
    const kinds = new Map<string, 'all' | 'category' | 'specific'>([['', 'all']]);
    for (const opt of ACTION_CATEGORY_OPTIONS) {
      items.push(opt.value);
      labels.set(opt.value, t(opt.labelKey));
      kinds.set(opt.value, 'category');
    }
    for (const act of specificActions) {
      if (!labels.has(act)) {
        const localized = formatAuditActionLabel(act, t);
        items.push(act);
        labels.set(act, localized !== act ? `${localized} (${act})` : act);
        kinds.set(act, 'specific');
      }
    }
    return { items, labels, kinds };
  }, [specificActions, t]);

  const resolveActionLabel = (value: string | null) =>
    value === null ? '' : (actionMeta.labels.get(value) ?? value);

  return (
    <div className="flex flex-col gap-2" data-testid="activity-filters">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-48 flex-1 sm:max-w-64">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="pointer-events-none absolute top-1/2 start-2 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            size="sm"
            value={filters.requestId}
            aria-label={t('local.search_audit_placeholder')}
            placeholder={t('local.search_audit_placeholder')}
            data-testid="activity-request-id-filter"
            className="ps-8 pe-8 font-mono text-xs"
            onChange={(e) => onRequestIdChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                onRequestIdCommit(filters.requestId);
              }
            }}
          />
          {filters.requestId && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={t('common.clear')}
              className="absolute inset-y-0 end-1 my-auto text-muted-foreground hover:bg-transparent hover:text-foreground"
              onClick={() => onRequestIdCommit('')}
            >
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
            </Button>
          )}
        </div>

        <NativeSelect
          size="sm"
          className="w-36"
          aria-label={t('local.filter_time_range_aria')}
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

        {filters.timeRange === 'custom' && (
          <Field
            orientation="horizontal"
            className="w-auto flex-wrap items-center gap-2"
            data-testid="activity-custom-time-range"
          >
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <span>{t('local.time_from')}</span>
              <Input
                size="sm"
                type="datetime-local"
                value={filters.customFrom}
                aria-invalid={timeRangeInvalid || undefined}
                data-testid="activity-from-input"
                className="w-48 font-mono text-xs"
                onChange={(e) => onCustomFromChange(e.target.value)}
              />
            </label>
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <span>{t('local.time_to')}</span>
              <Input
                size="sm"
                type="datetime-local"
                value={filters.customTo}
                aria-invalid={timeRangeInvalid || undefined}
                data-testid="activity-to-input"
                className="w-48 font-mono text-xs"
                onChange={(e) => onCustomToChange(e.target.value)}
              />
            </label>
            <Button
              size="sm"
              variant={hasUnappliedCustomRange ? 'default' : 'outline'}
              data-testid="activity-apply-time-range"
              data-unapplied={hasUnappliedCustomRange ? 'true' : undefined}
              disabled={loading || timeRangeInvalid}
              onClick={() => {
                setAppliedCustomBounds({ from: filters.customFrom, to: filters.customTo });
                onApplyCustomRange();
              }}
            >
              {hasUnappliedCustomRange && (
                <span
                  aria-hidden="true"
                  className="size-2 shrink-0 rounded-full bg-primary-foreground"
                />
              )}
              {t('common.apply')}
            </Button>
            {timeRangeInvalid && <FieldError>{t('local.time_range_invalid')}</FieldError>}
          </Field>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2 border-t border-border/60 pt-2">
        <Combobox
          autoHighlight
          items={actionMeta.items}
          value={filters.action}
          itemToStringLabel={resolveActionLabel}
          onValueChange={(next) => onActionChange(next ?? '')}
        >
          <ComboboxInput
            size="sm"
            anchorRef={actionAnchor}
            aria-label={t('local.filter_action_aria')}
            data-testid="activity-action-filter"
            showClear={Boolean(filters.action)}
            className="w-52"
            placeholder={t('local.action_search_placeholder')}
          />
          <ComboboxContent anchor={actionAnchor} className="w-64">
            <ComboboxEmpty>{t('local.action_search_empty')}</ComboboxEmpty>
            <ComboboxList>
              {(val: string) => {
                const display = resolveActionLabel(val);
                const kind = actionMeta.kinds.get(val);
                return (
                  <ComboboxItem
                    key={val || '__all__'}
                    value={val}
                    data-testid={`activity-action-option-${val || 'all'}`}
                  >
                    <TruncatedTooltip
                      focusable={false}
                      className="min-w-0 flex-1"
                      content={display}
                    >
                      {display}
                    </TruncatedTooltip>
                    {kind === 'category' && (
                      <Badge variant="outline" className="h-4 shrink-0 px-2 text-3xs font-normal">
                        {t('local.action_badge_category')}
                      </Badge>
                    )}
                  </ComboboxItem>
                );
              }}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>

        <SegmentedControl
          size="sm"
          aria-label={t('local.filter_actor_aria')}
          data-testid="activity-actor-filter"
          value={filters.actor}
          onValueChange={(next) => onActorChange(next)}
        >
          <SegmentedControlItem value="" data-testid="activity-actor-all">
            {t('local.all_actors')}
          </SegmentedControlItem>
          <SegmentedControlItem value="admin" data-testid="activity-actor-admin">
            {formatAuditActorLabel('admin', t)}
          </SegmentedControlItem>
          <SegmentedControlItem value="mcp" data-testid="activity-actor-mcp">
            {formatAuditActorLabel('mcp', t)}
          </SegmentedControlItem>
        </SegmentedControl>

        {sites.length > 0 && (
          <NativeSelect
            size="sm"
            className="w-40"
            aria-label={t('local.filter_site_aria')}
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

        <SegmentedControl
          size="sm"
          aria-label={t('local.filter_decision_aria')}
          data-testid="activity-decision-filter"
          value={filters.decision}
          onValueChange={(next) => onDecisionChange(next)}
        >
          <SegmentedControlItem value="" data-testid="activity-decision-all">
            {t('local.all_decisions')}
          </SegmentedControlItem>
          <SegmentedControlItem value="allow" data-testid="activity-decision-allow">
            {t('local.allow')}
          </SegmentedControlItem>
          <SegmentedControlItem value="deny" data-testid="activity-decision-deny">
            {t('local.deny')}
          </SegmentedControlItem>
        </SegmentedControl>

        <Button
          type="button"
          size="sm"
          variant={filters.highRiskOnly ? 'destructive' : 'outline'}
          aria-pressed={filters.highRiskOnly}
          data-testid="activity-high-risk-filter"
          onClick={() => onHighRiskOnlyChange(!filters.highRiskOnly)}
        >
          {t('local.only_high_risk')}
        </Button>

        {hasFilters && (
          <Button
            size="sm"
            variant="ghost"
            data-testid="activity-reset-filters"
            onClick={() => {
              setAppliedCustomBounds({ from: '', to: '' });
              onReset();
            }}
          >
            {t('common.reset_filters')}
          </Button>
        )}
      </div>
    </div>
  );
};
