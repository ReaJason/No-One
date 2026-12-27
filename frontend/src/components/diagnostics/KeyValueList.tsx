import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Copy01Icon, Search01Icon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { Button } from '@/components/ui/button';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n, type I18nKey } from '@/lib/i18n';

interface KeyValueListProps {
  data: Record<string, string>;
  title?: string;
  emptyText: string;
  noMatchKey?: I18nKey;
  testId?: string;
  searchInputRef?: React.RefObject<HTMLInputElement | null>;
}

export const KeyValueList: React.FC<KeyValueListProps> = ({
  data,
  title,
  emptyText,
  noMatchKey = 'empty.kv_no_match',
  testId,
  searchInputRef,
}) => {
  const { t } = useI18n();
  const [query, setQuery] = useState('');

  const allEntries = useMemo(() => Object.entries(data || {}), [data]);
  const trimmedQuery = query.trim();

  const filteredEntries = useMemo(() => {
    const q = trimmedQuery.toLowerCase();
    if (!q) return allEntries;
    return allEntries.filter(
      ([k, v]) => k.toLowerCase().includes(q) || v.toLowerCase().includes(q)
    );
  }, [allEntries, trimmedQuery]);

  async function handleCopyRow(key: string, value: string) {
    const ok = await copyText(value);
    if (ok) {
      pushToast(t('diag.toast_copied_kv_value', { key }), 'success');
    } else {
      pushToast(t('common.copy_failed'), 'error');
    }
  }

  async function handleCopyFiltered() {
    if (filteredEntries.length === 0) return;
    const payload = filteredEntries.map(([k, v]) => `${k}=${v}`).join('\n');
    const ok = await copyText(payload);
    if (ok) {
      pushToast(t('diag.toast_copied_kv_filtered', { count: filteredEntries.length }), 'success');
    } else {
      pushToast(t('common.copy_failed'), 'error');
    }
  }

  return (
    <div className="flex flex-col gap-3 pt-2" data-testid={testId}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {title && <span className="text-xs font-semibold text-foreground">{title}</span>}
          <span
            className="font-mono text-xs tabular-nums text-muted-foreground"
            aria-live={trimmedQuery && filteredEntries.length > 0 ? 'polite' : 'off'}
          >
            {trimmedQuery
              ? t('diag.kv_count_filtered', {
                  shown: filteredEntries.length,
                  total: allEntries.length,
                })
              : t('diag.kv_count_total', { total: allEntries.length })}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <InputGroup size="sm" className="w-56 sm:w-64">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              ref={searchInputRef}
              aria-label={t('diag.filter_placeholder')}
              placeholder={t('diag.filter_placeholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <InputGroupAddon align="inline-end">
                <InputGroupButton
                  size="icon-xs"
                  aria-label={t('common.clear')}
                  onClick={() => setQuery('')}
                >
                  <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                </InputGroupButton>
              </InputGroupAddon>
            )}
          </InputGroup>

          {filteredEntries.length > 0 && (
            <Button size="sm" variant="ghost" onClick={handleCopyFiltered}>
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('diag.kv_copy_filtered')}
            </Button>
          )}
        </div>
      </div>

      <ScrollArea className="max-h-[34rem]" viewportClassName="pe-4 pb-2">
        <Table containerClassName="overflow-visible" className="table-fixed">
          <TableBody>
            {filteredEntries.map(([k, v]) => (
              <TableRow key={k} className="group/kv">
                <TableCell className="w-[34%] ps-3 align-top font-mono text-xs font-medium wrap-anywhere whitespace-normal text-foreground select-text">
                  {k}
                </TableCell>
                <TableCell className="pe-2 align-top font-mono text-xs wrap-anywhere whitespace-normal text-muted-foreground select-text">
                  <span>{v}</span>
                </TableCell>
                <TableCell align="end" className="w-10 pe-2 align-top">
                  <TooltipLabel content={t('diag.kv_copy_value', { key: k })}>
                    <button
                      type="button"
                      aria-label={t('diag.kv_copy_value', { key: k })}
                      className="inline-flex size-6 items-center justify-center rounded-sm text-muted-foreground opacity-0 transition-opacity hover:bg-muted hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/50 group-hover/kv:opacity-100 outline-none"
                      onClick={() => void handleCopyRow(k, v)}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                    </button>
                  </TooltipLabel>
                </TableCell>
              </TableRow>
            ))}
            {filteredEntries.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={3} className="p-0">
                  {allEntries.length === 0 ? (
                    <EmptyState size="row" title={emptyText} />
                  ) : (
                    <EmptyState
                      size="row"
                      announce
                      title={t(noMatchKey, { query: trimmedQuery })}
                      actions={[
                        {
                          label: t('common.clear'),
                          onClick: () => setQuery(''),
                          variant: 'link',
                        },
                      ]}
                    />
                  )}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </ScrollArea>
    </div>
  );
};
