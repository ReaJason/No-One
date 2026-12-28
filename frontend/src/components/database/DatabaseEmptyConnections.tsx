import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, FlashIcon, Radar01Icon, RefreshIcon } from '@hugeicons/core-free-icons';

import { getEngineMeta, type DiscoveredDbEndpoint } from '@/components/database/dbUtils';
import { EmptyState } from '@/components/empty/EmptyState';
import { Button } from '@/components/ui/button';
import { useI18n } from '@/lib/i18n';
import type { DatabaseConnectionInput } from '@/types';

interface DatabaseEmptyConnectionsProps {
  offlineCachedMode: boolean;
  reconnecting: boolean;
  discoveredEndpoints: DiscoveredDbEndpoint[];
  onReconnect?: () => void;
  onCreateConnection: () => void;
  onOpenSiteInspector: () => void;
  onSelectDiscoveredEndpoint: (draft: Partial<DatabaseConnectionInput>) => void;
}

export const DatabaseEmptyConnections: React.FC<DatabaseEmptyConnectionsProps> = ({
  offlineCachedMode,
  reconnecting,
  discoveredEndpoints,
  onReconnect,
  onCreateConnection,
  onOpenSiteInspector,
  onSelectDiscoveredEndpoint,
}) => {
  const { t } = useI18n();

  return (
    <div className="flex min-w-0 flex-1 flex-col items-center justify-center p-6">
      <EmptyState
        size="page"
        data-testid="db-no-connections-empty"
        icon={{ name: 'snapshot', tone: 'accent' }}
        title={t('db.empty_connections_title')}
        description={t('db.empty_connections_desc')}
        actions={
          offlineCachedMode && onReconnect
            ? [
                {
                  label: t('db.new_connection'),
                  onClick: onCreateConnection,
                  variant: 'primary',
                  icon: Add01Icon,
                  testId: 'db-empty-new-conn-btn',
                },
                {
                  label: t('ws.reconnect'),
                  onClick: onReconnect,
                  variant: 'secondary',
                  icon: RefreshIcon,
                  busy: reconnecting,
                },
              ]
            : [
                {
                  label: t('db.discover_site_databases'),
                  onClick: onOpenSiteInspector,
                  variant: 'primary',
                  icon: Radar01Icon,
                  disabled: offlineCachedMode,
                  testId: 'db-empty-discover-btn',
                },
                {
                  label: t('db.new_connection'),
                  onClick: onCreateConnection,
                  variant: 'secondary',
                  icon: Add01Icon,
                  testId: 'db-empty-new-conn-btn',
                },
              ]
        }
      >
        {discoveredEndpoints.length > 0 && (
          <div
            className="mt-4 flex flex-wrap items-center justify-center gap-2"
            data-testid="db-empty-discovered-endpoints"
          >
            <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
              <HugeiconsIcon icon={FlashIcon} strokeWidth={2} className="size-4 text-status-warn" />
              {t('db.discovered_endpoints_label')}
            </span>
            {discoveredEndpoints.map((ep) => (
              <Button
                key={ep.id}
                type="button"
                size="xs"
                variant="outline"
                data-testid={`db-empty-discovered-${ep.port}`}
                onClick={() =>
                  onSelectDiscoveredEndpoint({
                    name: `${ep.engine}-${ep.port}`,
                    engine: ep.engine,
                    host: ep.host,
                    port: ep.port,
                  })
                }
              >
                {getEngineMeta(ep.engine).shortLabel} · {ep.host}:{ep.port}
              </Button>
            ))}
          </div>
        )}
      </EmptyState>
    </div>
  );
};
