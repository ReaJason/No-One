import React from 'react';
import { RefreshIcon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { buildEmptyActions } from '@/components/proc-net/procNetHelpers';
import { useI18n } from '@/lib/i18n';

interface ProcNetArchivedEmptyProps {
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
}

export const ProcNetArchivedEmpty: React.FC<ProcNetArchivedEmptyProps> = ({
  onOpenSettings,
  onBackToDiagnostics,
}) => {
  const { t } = useI18n();
  return (
    <EmptyState
      size="page"
      picture={<DiagnosticsWireframe accent={false} locked />}
      title={t('empty.locked_archived', { tool: t('nav.procnet') })}
      description={t('empty.locked_archived_desc')}
      actions={buildEmptyActions(
        onOpenSettings && {
          label: t('empty.open_site_settings'),
          onClick: onOpenSettings,
          variant: 'primary',
        },
        onBackToDiagnostics && {
          label: t('empty.back_to_diagnostics'),
          onClick: onBackToDiagnostics,
          variant: 'ghost',
        }
      )}
    />
  );
};

interface ProcNetCachedEmptyProps {
  onReconnect?: () => void;
  reconnecting: boolean;
}

export const ProcNetCachedEmpty: React.FC<ProcNetCachedEmptyProps> = ({
  onReconnect,
  reconnecting,
}) => {
  const { t } = useI18n();
  return (
    <EmptyState
      size="page"
      data-testid="procnet-cached-empty"
      icon={{ name: 'offline', tone: 'accent' }}
      title={t('procnet.cached_empty_title')}
      description={t('procnet.cached_empty_desc')}
      actions={
        onReconnect
          ? [
              {
                label: t('ws.reconnect'),
                onClick: onReconnect,
                variant: 'secondary',
                icon: RefreshIcon,
                busy: reconnecting,
              },
            ]
          : undefined
      }
    />
  );
};
