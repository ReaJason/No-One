import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { Button } from '@/components/ui/button';
import { useI18n } from '@/lib/i18n';

interface Props {
  error: AppError;
  compact?: boolean;
  tone?: 'destructive' | 'warning';
  className?: string;
  showTechnicalDetails?: boolean;
  onRetry?: () => void;
  retryLabel?: string;
  retryDisabled?: boolean;
  retrying?: boolean;
  onDismiss?: () => void;
  actions?: React.ReactNode;
}

export const ErrorFeedbackPanel: React.FC<Props> = ({
  error,
  compact = false,
  tone = 'destructive',
  className,
  showTechnicalDetails = false,
  onRetry,
  retryLabel,
  retryDisabled = false,
  retrying = false,
  onDismiss,
  actions,
}) => {
  const { t } = useI18n();
  const isWarning = tone === 'warning';
  const hasFooterActions = Boolean(onRetry || onDismiss || actions);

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

      {hasFooterActions && (
        <div
          className={cn(
            'ml-6 flex flex-wrap items-center justify-end gap-2 border-t pt-3',
            isWarning ? 'border-status-warn/25' : 'border-destructive/15',
            compact && 'pt-2'
          )}
          data-testid="error-feedback-actions"
        >
          {actions}
          {onDismiss && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={onDismiss}
              data-testid="error-feedback-dismiss"
            >
              {t('common.dismiss')}
            </Button>
          )}
          {onRetry && (
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={retryDisabled || retrying}
              aria-busy={retrying || undefined}
              onClick={onRetry}
              data-testid="error-feedback-retry"
            >
              <HugeiconsIcon
                icon={RefreshIcon}
                strokeWidth={2}
                data-icon="inline-start"
                className={retrying ? 'animate-spin' : undefined}
              />
              <span>{retryLabel ?? t('common.retry')}</span>
            </Button>
          )}
        </div>
      )}
    </div>
  );
};
