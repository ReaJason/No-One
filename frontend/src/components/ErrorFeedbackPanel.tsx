import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { useI18n } from '@/lib/i18n';

interface Props {
  error: AppError;
  compact?: boolean;
  tone?: 'destructive' | 'warning';
  className?: string;
  showTechnicalDetails?: boolean;
}

export const ErrorFeedbackPanel: React.FC<Props> = ({
  error,
  compact = false,
  tone = 'destructive',
  className,
  showTechnicalDetails = false,
}) => {
  const { t } = useI18n();
  const isWarning = tone === 'warning';

  return (
    <div
      role={isWarning ? 'status' : 'alert'}
      aria-live={isWarning ? 'polite' : undefined}
      className={cn(
        'flex flex-col gap-3 rounded-md border p-4 text-xs',
        isWarning
          ? 'border-status-warn/40 bg-status-warn/8 text-foreground'
          : 'border-destructive/25 bg-destructive/5 text-foreground',
        compact && 'gap-2 p-3',
        className
      )}
      data-testid={compact ? 'error-feedback-compact' : 'connection-error-card'}
    >
      <div className="flex items-start gap-2">
        <HugeiconsIcon
          icon={AlertCircleIcon}
          strokeWidth={2}
          aria-hidden="true"
          className={cn('size-4 shrink-0', isWarning ? 'text-status-warn' : 'text-destructive')}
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

      {showTechnicalDetails && (
        <ErrorDetailsDisclosure
          key={error.technicalDetail}
          error={error}
          className="pl-6"
          defaultOpen
        />
      )}

      {error.nextSteps.length > 0 && (
        <div className="flex flex-col gap-1 pl-6" data-testid="connection-error-next-steps">
          <span className="text-2xs font-medium text-muted-foreground">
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

      {!showTechnicalDetails && <ErrorDetailsDisclosure error={error} className="pl-6" />}
    </div>
  );
};
