import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, CheckmarkCircle02Icon, Wifi01Icon } from '@hugeicons/core-free-icons';

import { classifyError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { sanitizeConnectionTestError } from '@/components/site-config/connectionTestError';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';

export interface ConnectionTestState {
  status: 'idle' | 'testing' | 'ok' | 'error';
  elapsedMs: number;
  rttMs?: number;
  runtimeReported?: string;
  runtimeMatch?: boolean;
  errorText?: string;
  errorRaw?: unknown;
}

interface FeedbackProps {
  state: ConnectionTestState;
  runtimeLabel: string;
  allowCachedModeHint?: boolean;
}

export const ConnectionTestFeedback: React.FC<FeedbackProps> = ({
  state,
  runtimeLabel,
  allowCachedModeHint = true,
}) => {
  const { t, locale } = useI18n();
  if (state.status === 'idle') return null;

  const rawErrorInfo =
    state.status === 'error' && state.errorRaw !== undefined
      ? classifyError(state.errorRaw, locale)
      : null;
  const errorInfo = rawErrorInfo
    ? sanitizeConnectionTestError(
        rawErrorInfo,
        allowCachedModeHint,
        t('modal.test_retry_bind_hint')
      )
    : null;
  const mismatchError =
    state.status === 'ok' && state.runtimeMatch === false
      ? classifyError(
          {
            code: 'runtime_mismatch',
            message: `expected=${runtimeLabel}, reported=${state.runtimeReported || ''}`,
          },
          locale
        )
      : null;
  const progressPct =
    state.status === 'testing'
      ? Math.min(92, Math.round(18 + (state.elapsedMs / 8000) * 74))
      : state.status === 'ok'
        ? 100
        : 0;

  if (state.status === 'testing') {
    return (
      <div className="flex flex-col gap-2" data-testid="create-site-testing-progress">
        <div className="flex items-center justify-between text-2xs text-muted-foreground">
          <span className="flex items-center gap-2">
            <Spinner className="size-3" />
            {t('modal.testing_probe')}
          </span>
          <span className="font-mono tabular-nums">{(state.elapsedMs / 1000).toFixed(1)}s</span>
        </div>
        <Progress value={progressPct} aria-label={t('modal.connection_test')} />
      </div>
    );
  }

  if (state.status === 'ok') {
    return (
      <div className="flex flex-col gap-2">
        <div
          className="flex flex-wrap items-center gap-2 text-xs text-status-ok"
          data-testid="create-site-test-result"
        >
          <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} className="size-4 shrink-0" />
          <span>
            {t('modal.test_handshake_ok')} ·{' '}
            <strong className="font-mono">{state.runtimeReported}</strong>
          </span>
          {state.rttMs !== undefined && (
            <span className="font-mono text-2xs tabular-nums text-status-ok">
              {state.rttMs}
              {'\u00A0'}ms
            </span>
          )}
          {state.runtimeMatch === false && (
            <span className="text-2xs text-status-warn">
              {t('modal.test_runtime_mismatch', { runtime: runtimeLabel })}
            </span>
          )}
        </div>
        {mismatchError && <ErrorFeedbackPanel error={mismatchError} compact tone="warning" />}
      </div>
    );
  }

  return (
    <div data-testid="create-site-test-error">
      {errorInfo ? (
        <ErrorFeedbackPanel error={errorInfo} compact />
      ) : (
        <div className="flex items-start gap-2 rounded-md border border-destructive/25 bg-destructive/5 p-3 text-xs text-destructive">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
          <span className="break-words">{state.errorText}</span>
        </div>
      )}
    </div>
  );
};

interface Props {
  state: ConnectionTestState;
  runtimeLabel: string;
  disabled: boolean;
  allowCachedModeHint?: boolean;
  onTest: () => void;
  onCancel: () => void;
}

export const ConnectionTestBar: React.FC<Props> = ({
  state,
  runtimeLabel,
  disabled,
  allowCachedModeHint = true,
  onTest,
  onCancel,
}) => {
  const { t } = useI18n();

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex items-center gap-2 text-xs font-medium text-foreground">
          <HugeiconsIcon
            icon={Wifi01Icon}
            strokeWidth={2}
            className="size-4 text-muted-foreground"
          />
          {t('modal.connection_test')}
        </span>
        <div className="flex items-center gap-2">
          {state.status === 'testing' ? (
            <Button type="button" size="xs" variant="outline" onClick={onCancel}>
              {t('modal.cancel_test')}
            </Button>
          ) : (
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="create-site-test-btn"
              disabled={disabled}
              onClick={onTest}
            >
              <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('modal.test_connection')}
            </Button>
          )}
        </div>
      </div>

      <ConnectionTestFeedback
        state={state}
        runtimeLabel={runtimeLabel}
        allowCachedModeHint={allowCachedModeHint}
      />
    </div>
  );
};
