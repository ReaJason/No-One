import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatBytes } from '@/components/diagnostics/formatters';
import { Button } from '@/components/ui/button';
import { useI18n } from '@/lib/i18n';

export function parseNumericBytes(raw?: string): string {
  if (!raw) return '-';
  const num = Number(raw);
  if (!Number.isFinite(num) || num < 0) return raw;
  return formatBytes(num);
}

export function KeyValueRow({
  label,
  value,
  mono = true,
  hideIfEmpty = false,
  onCopy,
}: {
  label: string;
  value?: string;
  mono?: boolean;
  hideIfEmpty?: boolean;
  onCopy?: () => void;
}) {
  const { t } = useI18n();
  if (hideIfEmpty && (value === undefined || value === '')) return null;
  return (
    <div className="flex items-start justify-between gap-3 border-b border-border/60 py-2 text-xs last:border-b-0">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <div className="flex min-w-0 items-center gap-2">
        <span
          className={cn(
            'min-w-0 break-all text-right text-foreground select-text',
            mono && 'font-mono text-2xs'
          )}
        >
          {value || '-'}
        </span>
        {onCopy && value && (
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('common.copy')}
            onClick={onCopy}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
          </Button>
        )}
      </div>
    </div>
  );
}
