import type { ReactNode } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, PlusSignIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useI18n } from '@/lib/i18n';

export interface RepeaterKeyValueRow {
  id?: string;
  key: string;
  value?: string;
  enabled: boolean;
}

export interface RepeaterKeyValueMiddleColumn<T extends RepeaterKeyValueRow> {
  header: string;
  headClassName?: string;
  renderCell: (row: T, idx: number) => ReactNode;
}

export interface RepeaterKeyValueTableProps<T extends RepeaterKeyValueRow> {
  rows: T[];
  onUpdateRows: (updater: (rows: T[]) => T[]) => void;
  createRow: () => T;
  panelTestId?: string;
  addButtonTestId?: string;
  keyColumnHeader: string;
  keyColumnClassName?: string;
  valueColumnHeader: string;
  emptyMessage: string;
  addButtonLabel: string;
  keyPlaceholder: string;
  keyAriaLabel?: string;
  valuePlaceholder?: string;
  valueAriaLabel?: string;
  keyListId?: string;
  getValueListId?: (row: T) => string | undefined;
  getRowKey?: (row: T, idx: number) => string | number;
  getToggleTestId?: (idx: number) => string;
  getKeyTestId?: (idx: number) => string;
  getValueTestId?: (idx: number) => string;
  middleColumn?: RepeaterKeyValueMiddleColumn<T>;
  renderValueCell?: (row: T, idx: number) => ReactNode;
}

export function RepeaterKeyValueTable<T extends RepeaterKeyValueRow>({
  rows,
  onUpdateRows,
  createRow,
  panelTestId,
  addButtonTestId,
  keyColumnHeader,
  keyColumnClassName = 'w-[38%]',
  valueColumnHeader,
  emptyMessage,
  addButtonLabel,
  keyPlaceholder,
  keyAriaLabel,
  valuePlaceholder,
  valueAriaLabel,
  keyListId,
  getValueListId,
  getRowKey,
  getToggleTestId,
  getKeyTestId,
  getValueTestId,
  middleColumn,
  renderValueCell,
}: RepeaterKeyValueTableProps<T>) {
  const { t } = useI18n();
  const emptyColSpan = middleColumn ? 5 : 4;

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden" data-testid={panelTestId}>
      <ScrollArea
        orientation="both"
        className="min-h-0 flex-1 rounded-md border border-border/70"
        viewportClassName="pr-4 pb-4"
      >
        <Table containerClassName="overflow-visible" className="table-fixed">
          <TableHeader className="sticky top-0 z-10 bg-muted/95 backdrop-blur-xs">
            <TableRow className="hover:bg-transparent">
              <TableHead className="h-8 w-10 px-2 text-center [&:has([role=checkbox])]:pr-2">
                <Checkbox
                  aria-label={t('repeater.toggle_all_rows')}
                  disabled={rows.length === 0}
                  checked={rows.length > 0 && rows.every((r) => r.enabled)}
                  onCheckedChange={(checked) =>
                    onUpdateRows((prev) => prev.map((r) => ({ ...r, enabled: checked })))
                  }
                />
              </TableHead>
              <TableHead
                className={cn('h-8 text-2xs font-medium text-muted-foreground', keyColumnClassName)}
              >
                {keyColumnHeader}
              </TableHead>
              {middleColumn && (
                <TableHead
                  className={cn(
                    'h-8 text-2xs font-medium text-muted-foreground',
                    middleColumn.headClassName
                  )}
                >
                  {middleColumn.header}
                </TableHead>
              )}
              <TableHead className="h-8 text-2xs font-medium text-muted-foreground">
                {valueColumnHeader}
              </TableHead>
              <TableHead className="h-8 w-10 px-2" />
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.length === 0 ? (
              <TableRow className="hover:bg-transparent">
                <TableCell
                  colSpan={emptyColSpan}
                  className="py-4 text-center text-xs whitespace-normal text-muted-foreground"
                >
                  {emptyMessage}
                </TableCell>
              </TableRow>
            ) : (
              rows.map((row, idx) => (
                <TableRow key={getRowKey ? getRowKey(row, idx) : row.id || idx}>
                  <TableCell className="text-center [&:has([role=checkbox])]:pr-2">
                    <Checkbox
                      aria-label={t('repeater.toggle_row')}
                      checked={row.enabled}
                      onCheckedChange={(checked) =>
                        onUpdateRows((prev) =>
                          prev.map((r, i) => (i === idx ? { ...r, enabled: checked } : r))
                        )
                      }
                      data-testid={getToggleTestId?.(idx)}
                    />
                  </TableCell>
                  <TableCell>
                    <Input
                      size="sm"
                      list={keyListId}
                      value={row.key}
                      onChange={(e) =>
                        onUpdateRows((prev) =>
                          prev.map((r, i) => (i === idx ? { ...r, key: e.target.value } : r))
                        )
                      }
                      aria-label={keyAriaLabel ?? keyColumnHeader}
                      placeholder={keyPlaceholder}
                      className="font-mono text-xs"
                      data-testid={getKeyTestId?.(idx)}
                    />
                  </TableCell>
                  {middleColumn && <TableCell>{middleColumn.renderCell(row, idx)}</TableCell>}
                  <TableCell>
                    {renderValueCell ? (
                      renderValueCell(row, idx)
                    ) : (
                      <Input
                        size="sm"
                        list={getValueListId?.(row)}
                        value={row.value ?? ''}
                        onChange={(e) =>
                          onUpdateRows((prev) =>
                            prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r))
                          )
                        }
                        aria-label={valueAriaLabel ?? valueColumnHeader}
                        placeholder={valuePlaceholder}
                        className="font-mono text-xs"
                        data-testid={getValueTestId?.(idx)}
                      />
                    )}
                  </TableCell>
                  <TableCell className="text-center">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => onUpdateRows((prev) => prev.filter((_, i) => i !== idx))}
                      aria-label={t('common.delete')}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                    </Button>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </ScrollArea>
      <div className="shrink-0">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => onUpdateRows((prev) => [...prev, createRow()])}
          data-testid={addButtonTestId}
        >
          <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} />
          {addButtonLabel}
        </Button>
      </div>
    </div>
  );
}
