import React, { useId } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Delete02Icon,
} from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { Button } from '@/components/ui/button';
import { mergeAriaDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/lib/i18n';

export interface KeyValueRow {
  id: number;
  name: string;
  value: string;
}

export interface KeyValueValidation {
  emptyKeyIds: Set<number>;
  duplicateKeyIds: Set<number>;
  hasEmptyKey: boolean;
  hasDuplicateKey: boolean;
}

export function validateKeyValueRows(
  rows: KeyValueRow[],
  caseInsensitive = false
): KeyValueValidation {
  const emptyKeyIds = new Set<number>();
  const duplicateKeyIds = new Set<number>();
  const seen = new Map<string, number>();

  for (const r of rows) {
    const k = r.name.trim();
    const v = r.value.trim();
    if (!k && !v) continue;
    if (!k) {
      emptyKeyIds.add(r.id);
      continue;
    }
    const normalized = caseInsensitive ? k.toLowerCase() : k;
    const firstId = seen.get(normalized);
    if (firstId !== undefined) {
      duplicateKeyIds.add(firstId);
      duplicateKeyIds.add(r.id);
    } else {
      seen.set(normalized, r.id);
    }
  }

  return {
    emptyKeyIds,
    duplicateKeyIds,
    hasEmptyKey: emptyKeyIds.size > 0,
    hasDuplicateKey: duplicateKeyIds.size > 0,
  };
}

export function recordToKeyValueRows(
  rec?: Record<string, string>,
  nextId?: () => number
): KeyValueRow[] {
  if (!rec) return [];
  return Object.entries(rec).map(([name, value], idx) => ({
    id: nextId ? nextId() : idx + 1,
    name,
    value,
  }));
}

export function keyValueRowsToRecord(rows: KeyValueRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const k = r.name.trim();
    const v = r.value.trim();
    if (!k) continue;
    out[k] = v;
  }
  return out;
}

export interface KeyValuePreset {
  label: string;
  name: string;
  value: string;
}

interface Props {
  title: string;
  expanded: boolean;
  onToggleExpanded: () => void;
  rows: KeyValueRow[];
  onAddRow: () => void;
  onUpdateRow: (id: number, field: 'name' | 'value', value: string) => void;
  onRemoveRow: (id: number) => void;
  presets?: KeyValuePreset[];
  onAddPreset?: (name: string, value: string) => void;
  emptyTitle: string;
  helperNote?: string;
  emptyHint?: string;
  namePlaceholder: string;
  valuePlaceholder: string;
  nameAriaLabel?: string;
  valueAriaLabel?: string;
  removeAriaLabel: string;
  toggleTestId: string;
  editorTestId: string;
  editorId?: string;
  addTestId: string;
  rowNameTestIdPrefix: string;
  rowValueTestIdPrefix: string;
  rowRemoveTestIdPrefix: string;
  caseInsensitiveKeys?: boolean;
  readOnly?: boolean;
}

export const KeyValueListEditor: React.FC<Props> = ({
  title,
  expanded,
  onToggleExpanded,
  rows,
  onAddRow,
  onUpdateRow,
  onRemoveRow,
  presets,
  onAddPreset,
  emptyTitle,
  helperNote,
  emptyHint,
  namePlaceholder,
  valuePlaceholder,
  nameAriaLabel,
  valueAriaLabel,
  removeAriaLabel,
  toggleTestId,
  editorTestId,
  editorId,
  addTestId,
  rowNameTestIdPrefix,
  rowValueTestIdPrefix,
  rowRemoveTestIdPrefix,
  caseInsensitiveKeys = false,
  readOnly = false,
}) => {
  const { t } = useI18n();
  const baseId = useId();
  const helperId = `${baseId}-helper`;
  const emptyErrId = `${baseId}-empty-err`;
  const dupWarnId = `${baseId}-dup-warn`;
  const activeCount = rows.filter((r) => r.name.trim()).length;
  const validation = validateKeyValueRows(rows, caseInsensitiveKeys);
  const resolvedEmptyTitle = emptyTitle || emptyHint || '';

  return (
    <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
      <div className="flex items-center justify-between gap-2">
        <button
          type="button"
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
          onClick={onToggleExpanded}
          data-testid={toggleTestId}
          aria-expanded={expanded}
          aria-controls={editorId}
        >
          <HugeiconsIcon
            icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span className="truncate">{title}</span>
          {activeCount > 0 && (
            <span className="rounded-sm bg-primary/15 px-2 py-1 font-mono text-3xs text-primary">
              {activeCount}
            </span>
          )}
          {validation.hasEmptyKey && (
            <span className="rounded-sm bg-destructive/15 px-2 py-1 text-3xs font-medium text-destructive">
              {t('modal.kv_invalid_badge')}
            </span>
          )}
        </button>

        {expanded && (
          <button
            type="button"
            className="inline-flex shrink-0 cursor-pointer items-center gap-1 text-2xs font-medium text-primary hover:underline"
            data-testid={addTestId}
            disabled={readOnly}
            onClick={onAddRow}
          >
            <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-3" />
            {t('common.add_row')}
          </button>
        )}
      </div>

      {expanded && (
        <div id={editorId} className="flex flex-col gap-3 pt-1" data-testid={editorTestId}>
          {presets && presets.length > 0 && onAddPreset && (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-2xs text-muted-foreground">{t('modal.presets')}</span>
              {presets.map((preset) => (
                <button
                  key={preset.name}
                  type="button"
                  className="cursor-pointer rounded-sm border border-border px-2 py-1 font-mono text-3xs text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground"
                  onClick={() => onAddPreset(preset.name, preset.value)}
                >
                  {preset.label}
                </button>
              ))}
            </div>
          )}

          {helperNote && (
            <p id={helperId} className="text-2xs text-muted-foreground">
              {helperNote}
            </p>
          )}

          {rows.length === 0 ? (
            <EmptyState size="row" className="px-0" title={resolvedEmptyTitle} />
          ) : (
            <div className="flex flex-col gap-2">
              {rows.map((row, idx) => {
                const isEmptyKey = validation.emptyKeyIds.has(row.id);
                const isDupKey = validation.duplicateKeyIds.has(row.id);
                return (
                  <div key={row.id} className="flex items-center gap-2">
                    <Input
                      size="sm"
                      className="w-36 shrink-0 font-mono text-2xs"
                      data-testid={`${rowNameTestIdPrefix}-${idx}`}
                      aria-label={nameAriaLabel}
                      aria-invalid={isEmptyKey || isDupKey || undefined}
                      aria-describedby={mergeAriaDescribedBy(
                        helperNote ? helperId : undefined,
                        isEmptyKey ? emptyErrId : undefined,
                        isDupKey ? dupWarnId : undefined
                      )}
                      placeholder={namePlaceholder}
                      value={row.name}
                      disabled={readOnly}
                      onChange={(e) => onUpdateRow(row.id, 'name', e.target.value)}
                    />
                    <Input
                      size="sm"
                      className="min-w-0 flex-1 font-mono text-2xs"
                      data-testid={`${rowValueTestIdPrefix}-${idx}`}
                      aria-label={valueAriaLabel}
                      aria-describedby={helperNote ? helperId : undefined}
                      placeholder={valuePlaceholder}
                      value={row.value}
                      disabled={readOnly}
                      onChange={(e) => onUpdateRow(row.id, 'value', e.target.value)}
                    />
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      data-testid={`${rowRemoveTestIdPrefix}-${idx}`}
                      aria-label={removeAriaLabel}
                      disabled={readOnly}
                      onClick={() => onRemoveRow(row.id)}
                    >
                      <HugeiconsIcon
                        icon={Delete02Icon}
                        strokeWidth={2}
                        className="size-4 text-muted-foreground"
                      />
                    </Button>
                  </div>
                );
              })}
            </div>
          )}

          {validation.hasEmptyKey && (
            <p
              id={emptyErrId}
              role="alert"
              className="text-2xs text-destructive"
              data-testid={`${editorTestId}-empty-key-error`}
            >
              {t('modal.kv_empty_key_error')}
            </p>
          )}
          {validation.hasDuplicateKey && (
            <p
              id={dupWarnId}
              className="text-2xs text-status-warn"
              data-testid={`${editorTestId}-dup-key-warn`}
            >
              {t('modal.kv_duplicate_key_warn')}
            </p>
          )}
        </div>
      )}
    </div>
  );
};
