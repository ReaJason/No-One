import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { Button } from '@/components/ui/button';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';

interface Props {
  error: AppError;
  compact?: boolean;
  tone?: 'destructive' | 'warning';
  className?: string;
}

export const ErrorFeedbackPanel: React.FC<Props> = ({
  error,
  compact = false,
  tone = 'destructive',
  className,
}) => {
  const { t } = useI18n();
  const [detailsOpen, setDetailsOpen] = useState(false);
  const isWarning = tone === 'warning';

  async function handleCopyDetails() {
    const payload = error.technicalDetail || error.code;
    if (!payload) return;
    if (await copyText(payload)) {
      pushToast(t('err.details_copied'), 'success');
    }
  }

  return (
    <div
      className={cn(
        'flex flex-col gap-2.5 rounded-md border px-3.5 py-3 text-xs',
        isWarning
          ? 'border-status-warn/40 bg-status-warn/8 text-foreground'
          : 'border-destructive/25 bg-destructive/5 text-foreground',
        compact && 'gap-2 px-3 py-2.5',
        className
      )}
      data-testid={compact ? 'error-feedback-compact' : 'connection-error-card'}
    >
      <div className="flex items-start gap-2">
        <HugeiconsIcon
          icon={AlertCircleIcon}
          strokeWidth={2}
          className={cn(
            'mt-0.5 size-3.5 shrink-0',
            isWarning ? 'text-status-warn' : 'text-destructive'
          )}
        />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div
            className={cn(
              'font-medium leading-snug',
              isWarning ? 'text-status-warn' : 'text-destructive'
            )}
            data-testid="error-feedback-title"
          >
            {error.title}
          </div>
          <p className="leading-relaxed text-foreground/90" data-testid="error-feedback-summary">
            {error.summary}
          </p>
        </div>
      </div>

      {error.nextSteps.length > 0 && (
        <div className="flex flex-col gap-1 pl-5.5" data-testid="connection-error-next-steps">
          <span className="text-[11px] font-medium text-muted-foreground">
            {t('err.next_steps_title')}
          </span>
          <ol className="flex list-decimal flex-col gap-1 pl-4 text-muted-foreground">
            {error.nextSteps.map((step, idx) => (
              <li key={idx} className="leading-relaxed">
                {step}
              </li>
            ))}
          </ol>
        </div>
      )}

      {error.technicalDetail && (
        <div className="pl-5.5 text-[11px] text-muted-foreground" data-testid="connection-error-details">
          <button
            type="button"
            aria-expanded={detailsOpen}
            onClick={() => setDetailsOpen((v) => !v)}
            className="inline-flex cursor-pointer items-center gap-1 select-none font-medium transition-colors hover:text-foreground"
          >
            <HugeiconsIcon
              icon={detailsOpen ? ArrowDown01Icon : ArrowRight01Icon}
              strokeWidth={2}
              className="size-3.5 shrink-0"
            />
            <span>{t('err.technical_details')}</span>
          </button>
          {detailsOpen && (
            <div className="mt-1.5 flex flex-col gap-1.5 rounded-md bg-background/70 p-2 font-mono text-[11px] break-all text-muted-foreground">
              <div className="flex items-center justify-between gap-2">
                <span>
                  {t('err.error_code_label')}: <strong className="text-foreground">{error.code}</strong>
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  className="h-5 px-1.5 text-[10px]"
                  onClick={handleCopyDetails}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('err.copy_details')}
                </Button>
              </div>
              <div className="whitespace-pre-wrap text-[11px] text-muted-foreground">
                {error.technicalDetail}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
