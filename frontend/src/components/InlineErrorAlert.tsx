import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon } from '@hugeicons/core-free-icons';

import { formatErrorMessage, type AppError } from '@/api';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
import { useI18n } from '@/lib/i18n';

export type InlineErrorValue = string | AppError | null | undefined;

export function isAppErrorValue(value: InlineErrorValue): value is AppError {
  return (
    typeof value === 'object' &&
    value !== null &&
    'category' in value &&
    'code' in value &&
    'summary' in value
  );
}

interface Props {
  error: InlineErrorValue;
  className?: string;
  action?: React.ReactNode;
  'data-testid'?: string;
}

export const InlineErrorAlert: React.FC<Props> = ({
  error,
  className,
  action,
  'data-testid': testId,
}) => {
  const { locale } = useI18n();
  if (!error) return null;

  if (!isAppErrorValue(error)) {
    return (
      <Alert variant="destructive" className={className} data-testid={testId}>
        <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
        <AlertDescription className="break-words">{error}</AlertDescription>
        {action && <AlertAction>{action}</AlertAction>}
      </Alert>
    );
  }

  return (
    <Alert variant="destructive" className={className} data-testid={testId}>
      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
      <AlertDescription className="flex min-w-0 flex-col gap-1 break-words">
        <span>{formatErrorMessage(error, locale, { includeDetail: true })}</span>
        {error.technicalDetail && <ErrorDetailsDisclosure error={error} />}
      </AlertDescription>
      {action && <AlertAction>{action}</AlertAction>}
    </Alert>
  );
};
