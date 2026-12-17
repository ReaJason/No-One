import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Search01Icon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table';
import { useI18n, type I18nKey } from '@/lib/i18n';

interface KeyValueListProps {
  data: Record<string, string>;
  title?: string;
  emptyText: string;
  noMatchKey?: I18nKey;
  testId?: string;
}

export const KeyValueList: React.FC<KeyValueListProps> = ({
  data,
  title,
  emptyText,
  noMatchKey = 'empty.kv_no_match',
  testId,
}) => {
  const { t } = useI18n();
  const [query, setQuery] = useState('');

  const allEntries = useMemo(() => Object.entries(data || {}), [data]);

  const filteredEntries = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return allEntries;
    return allEntries.filter(
      ([k, v]) => k.toLowerCase().includes(q) || v.toLowerCase().includes(q)
    );
  }, [allEntries, query]);

  return (
    <div className="flex flex-col gap-3 pt-2" data-testid={testId}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {title && (
            <div className="flex items-baseline gap-2 text-xs font-semibold text-foreground">
              <span>{title}</span>
              <span className="font-mono text-[11px] font-normal tabular-nums text-muted-foreground">
                {filteredEntries.length}
              </span>
            </div>
          )}
        </div>
        <InputGroup className="w-48 sm:w-60">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            placeholder={t('diag.filter_placeholder')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </InputGroup>
      </div>

      <ScrollArea orientation="both" className="max-h-80" viewportClassName="pr-4 pb-4">
        <Table containerClassName="overflow-visible">
          <TableBody>
            {filteredEntries.map(([k, v]) => (
              <TableRow key={k}>
                <TableCell className="w-64 pl-2 align-top font-mono text-xs font-medium wrap-anywhere whitespace-normal text-foreground select-text">
                  {k}
                </TableCell>
                <TableCell className="pr-2 font-mono text-xs wrap-anywhere whitespace-normal text-muted-foreground select-text">
                  <span>{v}</span>
                </TableCell>
              </TableRow>
            ))}
            {filteredEntries.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={2} className="p-0">
                  {allEntries.length === 0 ? (
                    <EmptyState size="row" title={emptyText} />
                  ) : (
                    <EmptyState
                      size="row"
                      announce
                      title={t(noMatchKey, { query: query.trim() })}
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
