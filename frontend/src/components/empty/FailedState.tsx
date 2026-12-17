import React from 'react';
import { RefreshIcon } from '@hugeicons/core-free-icons';

import type { AppError, ErrorCategory } from '@/lib/errors';
import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';

const OFFLINE_CATEGORIES: ReadonlySet<ErrorCategory> = new Set([
  'connection_refused',
  'dns_failed',
  'timeout',
  'tls_failed',
  'proxy_failed',
  'network_error',
]);

export function isOfflineError(error: AppError): boolean {
  return OFFLINE_CATEGORIES.has(error.category);
}

export interface FailedStateProps {
  size: 'page' | 'card' | 'row';
  error: AppError;
  title: string;
  reassurance?: string;
  onRetry?: () => void;
  retrying: boolean;
  retryLabel?: string;
  primaryAction?: EmptyAction;
  secondaryAction?: EmptyAction;
  className?: string;
  'data-testid'?: string;
  retryTestId?: string;
}

export const FailedState: React.FC<FailedStateProps> = ({
  size,
  error,
  title,
  reassurance,
  onRetry,
  retrying,
  retryLabel,
  primaryAction,
  secondaryAction,
  className,
  'data-testid': testId,
  retryTestId,
}) => {
  const { t } = useI18n();
  const spinning = useDelayedLoading(retrying);

  const retryAction: EmptyAction | null = onRetry
    ? {
        label: retryLabel ?? t('empty.try_again'),
        onClick: onRetry,
        variant: size === 'page' ? 'secondary' : size === 'card' ? 'ghost' : 'link',
        icon: size === 'row' ? undefined : RefreshIcon,
        busy: spinning,
        disabled: retrying,
        testId: retryTestId,
      }
    : null;

  const actionList = [primaryAction, retryAction, secondaryAction].filter(
    (action): action is EmptyAction => Boolean(action)
  );
  const actions =
    actionList.length === 0
      ? undefined
      : actionList.length === 1
        ? ([actionList[0]] as const)
        : ([actionList[0], actionList[1]] as const);

  const iconName = isOfflineError(error) ? 'offline' : 'alert';
  const steps = error.nextSteps.slice(0, 3);
  const description = [error.summary, reassurance].filter(Boolean).join(' ');

  if (size !== 'page') {
    return (
      <EmptyState
        size={size}
        title={title}
        description={description || undefined}
        icon={{ name: iconName, tone: 'accent' }}
        actions={actions}
        className={className}
        data-testid={testId}
      >
        {size === 'card' && steps.length > 0 && (
          <p className="mt-1 text-xs/relaxed text-muted-foreground">{steps[0]}</p>
        )}
        <ErrorDetailsDisclosure error={error} className="mt-2" />
      </EmptyState>
    );
  }

  return (
    <EmptyState
      size="page"
      title={title}
      description={description}
      icon={{ name: iconName, tone: 'accent' }}
      actions={actions}
      className={className}
      data-testid={testId}
    >
      {steps.length > 1 && (
        <ol className="mt-3 flex list-decimal flex-col gap-1 pl-4 text-left text-xs/relaxed text-muted-foreground">
          {steps.map((step, idx) => (
            <li key={idx}>{step}</li>
          ))}
        </ol>
      )}
      {steps.length === 1 && (
        <p className="mt-2 text-xs/relaxed text-balance text-muted-foreground">{steps[0]}</p>
      )}
      <ErrorDetailsDisclosure error={error} className="mt-3" />
    </EmptyState>
  );
};
