import React, { useMemo } from 'react';

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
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
import type { TranslateFn } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { PortScanHistoryEntry, RiskPortSpec } from '@/types';
import { CATEGORY_LABEL_KEY, RISK_SORT_WEIGHT, RiskLevelBadge } from './portScanUi';

interface OptionsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  timeoutMs: string;
  concurrency: string;
  defaultConcurrency: string;
  disabled: boolean;
  onTimeoutChange: (value: string) => void;
  onConcurrencyChange: (value: string) => void;
  t: TranslateFn;
}

export const PortScanOptionsDialog: React.FC<OptionsDialogProps> = ({
  open,
  onOpenChange,
  timeoutMs,
  concurrency,
  defaultConcurrency,
  disabled,
  onTimeoutChange,
  onConcurrencyChange,
  t,
}) => {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md" data-testid="portscan-options-dialog">
        <DialogHeader>
          <DialogTitle>{t('portscan.advanced_title')}</DialogTitle>
          <DialogDescription>{t('portscan.advanced_desc')}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4 py-1">
          <Field>
            <FieldLabel htmlFor="portscan-timeout">{t('portscan.timeout_ms')}</FieldLabel>
            <Input
              id="portscan-timeout"
              type="number"
              min={100}
              max={5000}
              value={timeoutMs}
              onChange={(e) => onTimeoutChange(e.target.value)}
              disabled={disabled}
              className="font-mono text-xs tabular-nums"
            />
            <FieldDescription>{t('portscan.timeout_hint')}</FieldDescription>
          </Field>

          <Field>
            <FieldLabel htmlFor="portscan-conc">{t('portscan.concurrency')}</FieldLabel>
            <Input
              id="portscan-conc"
              type="number"
              min={1}
              max={128}
              value={concurrency}
              onChange={(e) => onConcurrencyChange(e.target.value)}
              disabled={disabled}
              className="font-mono text-xs tabular-nums"
            />
            <FieldDescription>{t('portscan.concurrency_hint')}</FieldDescription>
          </Field>
        </div>
        <DialogFooter className="flex items-center justify-between sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={disabled}
            onClick={() => {
              onTimeoutChange('800');
              onConcurrencyChange(defaultConcurrency);
            }}
          >
            {t('portscan.advanced_reset')}
          </Button>
          <Button type="button" size="sm" onClick={() => onOpenChange(false)}>
            {t('portscan.advanced_done')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
};

interface CatalogDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  catalog: readonly RiskPortSpec[];
  t: TranslateFn;
}

export const PortScanCatalogDialog: React.FC<CatalogDialogProps> = ({
  open,
  onOpenChange,
  catalog,
  t,
}) => {
  const sortedCatalog = useMemo(() => {
    return [...catalog].sort((a, b) => {
      const weightDiff = RISK_SORT_WEIGHT[a.risk_level] - RISK_SORT_WEIGHT[b.risk_level];
      return weightDiff !== 0 ? weightDiff : a.port - b.port;
    });
  }, [catalog]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex max-h-[80vh] flex-col overflow-hidden sm:max-w-xl"
        data-testid="portscan-catalog-dialog"
      >
        <DialogHeader>
          <DialogTitle>{t('portscan.catalog_dialog_title', { count: catalog.length })}</DialogTitle>
          <DialogDescription>{t('portscan.catalog_dialog_desc')}</DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-hidden rounded-lg border border-border">
          <ScrollArea className="h-[52vh]">
            <Table containerClassName="overflow-visible">
              <TableHeader className="sticky top-0 z-10 bg-popover">
                <TableRow>
                  <TableHead className="w-20">{t('portscan.col_port')}</TableHead>
                  <TableHead>{t('portscan.col_service')}</TableHead>
                  <TableHead>{t('portscan.col_category')}</TableHead>
                  <TableHead className="w-28">{t('portscan.col_risk')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sortedCatalog.map((item) => (
                  <TableRow key={item.port}>
                    <TableCell className="font-mono font-semibold tabular-nums text-foreground">
                      {item.port}
                    </TableCell>
                    <TableCell className="font-medium text-foreground">{item.service}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {CATEGORY_LABEL_KEY[item.category]
                        ? t(CATEGORY_LABEL_KEY[item.category])
                        : item.category}
                    </TableCell>
                    <TableCell>
                      <RiskLevelBadge level={item.risk_level} t={t} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        </div>
      </DialogContent>
    </Dialog>
  );
};

interface DeleteHistoryDialogProps {
  entry: PortScanHistoryEntry | null;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
  t: TranslateFn;
}

export const PortScanDeleteHistoryDialog: React.FC<DeleteHistoryDialogProps> = ({
  entry,
  busy,
  onCancel,
  onConfirm,
  t,
}) => {
  return (
    <AlertDialog
      open={Boolean(entry)}
      onOpenChange={(next) => {
        if (!next && !busy) onCancel();
      }}
    >
      <AlertDialogContent data-testid="portscan-history-delete-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>{t('portscan.history_delete_title')}</AlertDialogTitle>
          <AlertDialogDescription>
            {entry
              ? t('portscan.history_delete_desc', {
                  ip: entry.target_ip,
                  time: formatLocalDateTime(entry.created_at),
                })
              : ''}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={busy}
            data-testid="portscan-history-delete-confirm-btn"
            onClick={onConfirm}
          >
            {t('common.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};

interface ClearHistoryDialogProps {
  open: boolean;
  count: number;
  busy: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirm: () => void;
  t: TranslateFn;
}

export const PortScanClearHistoryDialog: React.FC<ClearHistoryDialogProps> = ({
  open,
  count,
  busy,
  onOpenChange,
  onConfirm,
  t,
}) => {
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!busy) onOpenChange(next);
      }}
    >
      <AlertDialogContent data-testid="portscan-history-clear-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>{t('portscan.history_clear_title', { count })}</AlertDialogTitle>
          <AlertDialogDescription>{t('portscan.history_clear_desc')}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={busy}
            data-testid="portscan-history-clear-confirm-btn"
            onClick={onConfirm}
          >
            {t('portscan.history_clear')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};
