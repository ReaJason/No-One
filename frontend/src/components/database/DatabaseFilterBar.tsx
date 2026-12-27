import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Cancel01Icon,
  CodeIcon,
  FilterHorizontalIcon,
  PlayIcon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { useI18n } from '@/lib/i18n';
import type { DatabaseColumnMeta, DatabaseFilterCondition, DatabaseFilterOperator } from '@/types';

const FILTER_OPERATORS: readonly DatabaseFilterOperator[] = [
  '=',
  '!=',
  '>',
  '>=',
  '<',
  '<=',
  'LIKE',
  'NOT LIKE',
  'IN',
  'IS NULL',
  'IS NOT NULL',
];

interface Props {
  columns: DatabaseColumnMeta[];
  filters: DatabaseFilterCondition[];
  hasAppliedFilters?: boolean;
  rawWhereMode: boolean;
  rawWhere: string;
  disabled?: boolean;
  onChangeFilters: (next: DatabaseFilterCondition[]) => void;
  onChangeRawWhereMode: (rawMode: boolean) => void;
  onChangeRawWhere: (value: string) => void;
  onApply: () => void;
}

export const DatabaseFilterBar: React.FC<Props> = ({
  columns,
  filters,
  hasAppliedFilters,
  rawWhereMode,
  rawWhere,
  disabled = false,
  onChangeFilters,
  onChangeRawWhereMode,
  onChangeRawWhere,
  onApply,
}) => {
  const { t } = useI18n();
  const [adding, setAdding] = useState(false);
  const [draftCol, setDraftCol] = useState('');
  const [draftOp, setDraftOp] = useState<DatabaseFilterOperator>('=');
  const [draftVal, setDraftVal] = useState('');
  const [appliedNonEmpty, setAppliedNonEmpty] = useState(false);

  const effectiveHasApplied = hasAppliedFilters ?? appliedNonEmpty;

  const handleApply = () => {
    setAppliedNonEmpty(filters.length > 0);
    onApply();
  };

  const defaultCol = columns[0]?.name || '';
  const selectedCol = draftCol || defaultCol;
  const needsValue = draftOp !== 'IS NULL' && draftOp !== 'IS NOT NULL';

  const handleAddCondition = (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedCol) return;
    const next: DatabaseFilterCondition = {
      id: `flt-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      column: selectedCol,
      operator: draftOp,
      value: needsValue ? draftVal : '',
      enabled: true,
    };
    onChangeFilters([...filters, next]);
    setDraftVal('');
    setAdding(false);
  };

  return (
    <div
      data-testid="db-filter-bar"
      className="flex flex-wrap items-center gap-2 border-b border-border/70 bg-muted/15 px-3 py-2"
    >
      <Button
        type="button"
        size="xs"
        variant={rawWhereMode ? 'secondary' : 'ghost'}
        data-testid="db-filter-mode-toggle"
        onClick={() => onChangeRawWhereMode(!rawWhereMode)}
      >
        <HugeiconsIcon
          icon={rawWhereMode ? CodeIcon : FilterHorizontalIcon}
          strokeWidth={2}
          data-icon="inline-start"
        />
        {rawWhereMode ? t('db.filter_mode_sql') : t('db.filter_mode_pills')}
      </Button>

      {rawWhereMode ? (
        <form
          className="flex min-w-0 flex-1 items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            onApply();
          }}
        >
          <span className="shrink-0 font-mono text-2xs text-muted-foreground">WHERE</span>
          <Input
            size="sm"
            value={rawWhere}
            disabled={disabled}
            onChange={(e) => onChangeRawWhere(e.target.value)}
            aria-label={t('db.filter_where_placeholder')}
            placeholder={t('db.filter_where_placeholder')}
            className="h-7 min-w-0 flex-1 font-mono text-xs"
            data-testid="db-raw-where-input"
          />
          <Button
            type="submit"
            size="xs"
            variant="default"
            disabled={disabled}
            data-testid="db-filter-apply-btn"
          >
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            {t('db.filter_apply')}
          </Button>
        </form>
      ) : (
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          {filters.map((f) => (
            <div
              key={f.id}
              data-testid={`db-filter-pill-${f.column}`}
              className="inline-flex items-center gap-1 rounded-md border border-border bg-background px-2 py-1 font-mono text-2xs"
            >
              <span className="font-medium text-foreground">{f.column}</span>
              <span className="text-primary">{f.operator}</span>
              {f.operator !== 'IS NULL' && f.operator !== 'IS NOT NULL' && (
                <span className="max-w-36 truncate text-muted-foreground">{f.value}</span>
              )}
              <button
                type="button"
                aria-label={t('db.filter_remove')}
                className="text-muted-foreground hover:text-destructive"
                onClick={() => onChangeFilters(filters.filter((x) => x.id !== f.id))}
              >
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
              </button>
            </div>
          ))}

          {adding ? (
            <form
              onSubmit={handleAddCondition}
              className="flex flex-wrap items-center gap-1"
              data-testid="db-filter-add-form"
            >
              <NativeSelect
                size="sm"
                aria-label={t('db.filter_column')}
                value={selectedCol}
                onChange={(e) => setDraftCol(e.target.value)}
                className="w-32 [&_select]:h-7 [&_select]:py-0 [&_select]:font-mono [&_select]:text-xs"
              >
                {columns.map((col) => (
                  <NativeSelectOption key={col.name} value={col.name}>
                    {col.name}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              <NativeSelect
                size="sm"
                aria-label={t('db.filter_operator')}
                value={draftOp}
                onChange={(e) => setDraftOp(e.target.value as DatabaseFilterOperator)}
                className="w-28 [&_select]:h-7 [&_select]:py-0 [&_select]:font-mono [&_select]:text-xs"
              >
                {FILTER_OPERATORS.map((op) => (
                  <NativeSelectOption key={op} value={op}>
                    {op}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {needsValue && (
                <Input
                  size="sm"
                  value={draftVal}
                  onChange={(e) => setDraftVal(e.target.value)}
                  aria-label={t('db.filter_value_placeholder')}
                  placeholder={t('db.filter_value_placeholder')}
                  className="h-7 w-36 font-mono text-xs"
                  data-testid="db-filter-value-input"
                  // oxlint-disable-next-line jsx-a11y/no-autofocus -- non-modal inline filter editor
                  autoFocus
                />
              )}
              <Button
                type="submit"
                size="xs"
                variant="default"
                data-testid="db-filter-confirm-add-btn"
              >
                {t('common.add')}
              </Button>
              <Button type="button" size="xs" variant="ghost" onClick={() => setAdding(false)}>
                {t('common.cancel')}
              </Button>
            </form>
          ) : (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={disabled || columns.length === 0}
              data-testid="db-filter-add-btn"
              onClick={() => setAdding(true)}
            >
              <HugeiconsIcon icon={Add01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('db.filter_add')}
            </Button>
          )}

          {(filters.length > 0 || effectiveHasApplied) && (
            <Button
              type="button"
              size="xs"
              variant="default"
              disabled={disabled}
              data-testid="db-filter-apply-btn"
              onClick={handleApply}
            >
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
              {t('db.filter_apply')}
            </Button>
          )}
        </div>
      )}
    </div>
  );
};
