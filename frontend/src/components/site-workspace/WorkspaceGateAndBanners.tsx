import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Database01Icon, Link01Icon, Wifi01Icon } from '@hugeicons/core-free-icons';

import { classifyError, formatErrorMessage } from '@/api';

type ClassifiedError = ReturnType<typeof classifyError>;
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { ProbeElapsedIndicator } from '@/components/ProbeElapsedIndicator';
import type { GateState } from '@/components/site-workspace/workspaceHelpers';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { shortContractHash } from '@/lib/traffic/trafficProfile';
import type { Site } from '@/types';

interface WorkspaceGateScreenProps {
  siteId: string;
  site: Site | null;
  loading: boolean;
  refreshing: boolean;
  siteDeleted: boolean;
  loadError: string;
  loadErrorRaw: unknown;
  classifiedLoadError: ClassifiedError | null;
  gateState: GateState;
  gateFocusRef: React.RefObject<HTMLDivElement | null>;
  effectiveGateError: ClassifiedError;
  isGateConfigError: boolean;
  siteHasDrift: boolean;
  hasCachedData: boolean;
  totalCachedRecords: number;
  latestCachedAt: string | null;
  onBackToHub: () => void;
  onRetryFetchSite: () => void;
  onCancelProbe: () => void;
  onCancelProbeAndOpenSettings: () => void;
  onRetryProbe: () => void;
  onEnterCachedMode: (keepProbingInBackground: boolean) => void;
  onOpenSettings: () => void;
}

export const WorkspaceGateScreen: React.FC<WorkspaceGateScreenProps> = ({
  siteId,
  site,
  loading,
  refreshing,
  siteDeleted,
  loadError,
  loadErrorRaw,
  classifiedLoadError,
  gateState,
  gateFocusRef,
  effectiveGateError,
  isGateConfigError,
  siteHasDrift,
  hasCachedData,
  totalCachedRecords,
  latestCachedAt,
  onBackToHub,
  onRetryFetchSite,
  onCancelProbe,
  onCancelProbeAndOpenSettings,
  onRetryProbe,
  onEnterCachedMode,
  onOpenSettings,
}) => {
  const { t, locale } = useI18n();

  if (loading) {
    return (
      <div
        role="status"
        aria-busy="true"
        className="flex flex-col gap-4"
        data-testid="site-window-loading"
      >
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <Spinner className="size-4" />
          <span>{t('ws.loading_site')}</span>
        </div>
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <Skeleton className="h-48 w-full" />
          <Skeleton className="h-48 w-full" />
        </div>
      </div>
    );
  }

  if (siteDeleted || !site || Boolean(loadErrorRaw) || Boolean(loadError)) {
    if (siteDeleted) {
      return (
        <EmptyState
          size="page"
          data-testid="site-window-error"
          icon={{ name: 'globe', tone: 'neutral' }}
          title={t('empty.ws_deleted')}
          description={t('empty.ws_deleted_desc')}
          actions={[{ label: t('empty.back_to_hub'), onClick: onBackToHub, variant: 'primary' }]}
        />
      );
    }
    if (!site && !loadErrorRaw) {
      return (
        <EmptyState
          size="page"
          data-testid="site-window-error"
          icon={{ name: 'globe', tone: 'neutral' }}
          title={t('empty.ws_not_found', { id: siteId })}
          actions={[{ label: t('empty.back_to_hub'), onClick: onBackToHub, variant: 'primary' }]}
        />
      );
    }
    return (
      <FailedState
        size="page"
        data-testid="site-window-error"
        error={classifiedLoadError ?? classifyError(loadError || 'unknown', locale)}
        title={t('empty.ws_failed')}
        onRetry={onRetryFetchSite}
        retrying={loading || refreshing}
        secondaryAction={{
          label: t('empty.back_to_hub'),
          onClick: onBackToHub,
          variant: 'ghost',
        }}
      />
    );
  }

  if (gateState === 'probing') {
    return (
      <div
        ref={gateFocusRef}
        tabIndex={-1}
        className="flex flex-1 items-center justify-center py-8 outline-none"
        data-testid="site-connect-gate"
      >
        <div className="flex w-full max-w-lg flex-col gap-6">
          <ProbeElapsedIndicator
            key={site.id}
            siteName={site.name}
            endpoint={site.endpoint}
            proxyDisplay={site.proxy_display}
          />

          <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
            <div className="flex items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                data-testid="gate-cancel-btn"
                onClick={onCancelProbe}
              >
                {t('common.cancel')}
              </Button>
              <Button size="sm" variant="ghost" onClick={onCancelProbeAndOpenSettings}>
                {t('sites.settings')}
              </Button>
            </div>

            <Button
              size="sm"
              data-testid="skip-to-cache-btn"
              onClick={() => onEnterCachedMode(true)}
            >
              <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
              {hasCachedData
                ? t('ws.browse_cached_count', { total: totalCachedRecords })
                : t('ws.enter_cached_anytime')}
            </Button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      ref={gateFocusRef}
      tabIndex={-1}
      className="flex flex-1 flex-col items-center justify-center gap-3 pb-8 outline-none"
      data-testid="site-connect-failed"
    >
      <FailedState
        size="page"
        className="min-h-0 flex-none grid-rows-none py-4"
        error={effectiveGateError}
        title={t('empty.ws_connect_failed', { name: site.name })}
        reassurance={hasCachedData ? t('empty.ws_connect_failed_safe') : undefined}
        onRetry={isGateConfigError ? undefined : onRetryProbe}
        retrying={false}
        retryLabel={t('ws.retry_connection')}
        retryTestId="gate-retry-btn"
        primaryAction={
          isGateConfigError
            ? {
                label: t('ws.connection_settings'),
                onClick: onOpenSettings,
                variant: 'primary',
                testId: 'gate-configure-btn',
              }
            : undefined
        }
        secondaryAction={{
          label: hasCachedData ? t('ws.enter_cached') : t('ws.view_offline_diag'),
          onClick: () => onEnterCachedMode(false),
          variant: 'ghost',
          testId: 'enter-cached-mode-btn',
        }}
      />
      {siteHasDrift && (
        <Alert
          className="w-full max-w-md border-status-warn/40 bg-status-warn/10"
          data-testid="offline-drift-warning"
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription className="text-xs text-status-warn">
            {t('ws.drift_offline_hint', {
              active: shortContractHash(site.traffic_profile_hash),
              deployed: shortContractHash(site.deployed_traffic_hash),
            })}
          </AlertDescription>
        </Alert>
      )}
      <div className="flex flex-wrap items-center justify-center gap-3 text-xs text-muted-foreground">
        {hasCachedData && (
          <TooltipLabel
            content={formatLocalDateTime(latestCachedAt)}
            side="top"
            touchBehavior="tap"
          >
            <span
              tabIndex={0}
              className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
            >
              {t('ws.cached_summary_total', { total: totalCachedRecords })}
              {latestCachedAt
                ? ` · ${t('ws.last_synced', {
                    time: formatRelativeTime(latestCachedAt, locale),
                  })}`
                : ''}
            </span>
          </TooltipLabel>
        )}
        {isGateConfigError ? (
          <Button
            type="button"
            size="xs"
            variant="link"
            className="h-auto px-0"
            data-testid="gate-retry-btn"
            onClick={onRetryProbe}
          >
            {t('ws.retry_connection')}
          </Button>
        ) : (
          <Button
            type="button"
            size="xs"
            variant="link"
            className="h-auto px-0"
            data-testid="gate-configure-btn"
            onClick={onOpenSettings}
          >
            {t('ws.connection_settings')}
          </Button>
        )}
      </div>
    </div>
  );
};

interface WorkspaceStatusBannersProps {
  site: Site;
  gateState: GateState;
  cachedMode: boolean;
  confirmingBind: boolean;
  showConfirmBindSpinner: boolean;
  onConfirmCredentialInline: () => void;
  onOpenSettings: () => void;
  latestCachedAt: string | null;
  totalCachedRecords: number;
  reconnecting: boolean;
  showReconnectSpinner: boolean;
  probeErrorInfo: ClassifiedError | null;
  siteHasDrift: boolean;
  onReconnectBackground: () => void;
  runtimeMismatchError: ClassifiedError | null;
  reportedRuntime: string;
}

export const WorkspaceStatusBanners: React.FC<WorkspaceStatusBannersProps> = ({
  site,
  gateState,
  cachedMode,
  confirmingBind,
  showConfirmBindSpinner,
  onConfirmCredentialInline,
  onOpenSettings,
  latestCachedAt,
  totalCachedRecords,
  reconnecting,
  showReconnectSpinner,
  probeErrorInfo,
  siteHasDrift,
  onReconnectBackground,
  runtimeMismatchError,
  reportedRuntime,
}) => {
  const { t, locale } = useI18n();

  return (
    <>
      {!site.archived_at && !site.credential_bound && (
        <Alert className="shrink-0 border-status-warn/40" data-testid="unbound-credential-banner">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertTitle>{t('modal.credential_binding_required')}</AlertTitle>
          <AlertAction>
            <div className="flex items-center gap-2">
              <Button
                size="xs"
                data-testid="confirm-credential-btn"
                disabled={confirmingBind}
                onClick={onConfirmCredentialInline}
              >
                {showConfirmBindSpinner && <Spinner data-icon="inline-start" />}
                {t('modal.confirm_credential_binding')}
              </Button>
              <Button size="xs" variant="ghost" onClick={onOpenSettings}>
                {t('sites.settings')}
              </Button>
            </div>
          </AlertAction>
        </Alert>
      )}

      {!site.archived_at && !site.endpoint && (
        <Alert
          className="shrink-0 border-primary/30 bg-primary/5"
          data-testid="pending-deploy-banner"
        >
          <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="text-primary" />
          <AlertTitle>{t('ws.endpoint_not_configured')}</AlertTitle>
          <AlertAction>
            <Button size="xs" data-testid="open-site-settings-cta" onClick={onOpenSettings}>
              {t('ws.connection_settings')}
            </Button>
          </AlertAction>
        </Alert>
      )}

      {cachedMode && (
        <Alert
          className="shrink-0 border-status-warn/40 bg-status-warn/5"
          data-testid="cached-mode-banner"
        >
          <HugeiconsIcon icon={Database01Icon} strokeWidth={2} className="text-status-warn" />
          <AlertTitle>
            {t('ws.cached_mode_title')}
            {latestCachedAt && (
              <span className="ml-2 font-normal text-muted-foreground">
                · {formatRelativeTime(latestCachedAt, locale)}
              </span>
            )}
            {totalCachedRecords > 0 && (
              <span className="ml-2 font-normal text-muted-foreground">
                · {t('ws.cached_summary_total', { total: totalCachedRecords })}
              </span>
            )}
            {reconnecting && (
              <span className="ml-2 inline-flex items-center gap-1 font-normal text-muted-foreground">
                <Spinner className="size-3" /> {t('ws.reconnecting')}
              </span>
            )}
          </AlertTitle>
          {(probeErrorInfo || siteHasDrift) && (
            <AlertDescription className="flex flex-col gap-1">
              {probeErrorInfo && <span>{formatErrorMessage(probeErrorInfo, locale)}</span>}
              {siteHasDrift && (
                <span className="text-status-warn">
                  {t('ws.drift_offline_hint', {
                    active: shortContractHash(site.traffic_profile_hash),
                    deployed: shortContractHash(site.deployed_traffic_hash),
                  })}
                </span>
              )}
            </AlertDescription>
          )}
          <AlertAction>
            <div className="flex items-center gap-2">
              <Button
                size="xs"
                data-testid="cached-reconnect-btn"
                disabled={reconnecting}
                onClick={onReconnectBackground}
              >
                {showReconnectSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('ws.reconnect')}
              </Button>
              <Button size="xs" variant="ghost" onClick={onOpenSettings}>
                {t('sites.settings')}
              </Button>
            </div>
          </AlertAction>
        </Alert>
      )}

      {gateState === 'connected' && runtimeMismatchError && (
        <Alert
          className="shrink-0 border-status-warn/40 bg-status-warn/5"
          data-testid="runtime-mismatch-banner"
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertTitle>{t('ws.runtime_mismatch_banner_title')}</AlertTitle>
          <AlertDescription className="flex flex-col gap-1 text-xs">
            <span>
              {t('ws.runtime_mismatch_banner_desc', {
                expected: getRuntimeMeta(site.runtime, t).label,
                reported: reportedRuntime,
              })}
            </span>
            <span className="text-muted-foreground">{runtimeMismatchError.nextStep}</span>
          </AlertDescription>
          <AlertAction>
            <Button size="xs" variant="outline" onClick={onOpenSettings}>
              {t('ws.connection_settings')}
            </Button>
          </AlertAction>
        </Alert>
      )}
    </>
  );
};
