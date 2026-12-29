import React from 'react';

import { api, formatErrorHint } from '@/api';
import { DatabaseConnectionDialog } from '@/components/database/DatabaseConnectionDialog';
import { DatabaseQuickJumpDialog } from '@/components/database/DatabaseQuickJumpDialog';
import { DatabaseSiteInspectorDialog } from '@/components/database/DatabaseSiteInspectorDialog';
import type { DiscoveredDbEndpoint } from '@/components/database/dbUtils';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCatalogItem,
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseInspectionResult,
  DatabaseSavedQuery,
  Site,
} from '@/types';

interface DatabaseWorkspaceDialogsProps {
  site: Site;
  offlineCachedMode: boolean;
  transfers?: SiteTransfersController;
  connections: DatabaseConnection[];
  activeConnId: string | null;
  objects: DatabaseCatalogItem[];
  savedQueries: DatabaseSavedQuery[];
  discoveredEndpoints: DiscoveredDbEndpoint[];
  driverInspection?: DatabaseInspectionResult | null;
  connDialogOpen: boolean;
  editingConn: DatabaseConnection | null;
  connInitialDraft: Partial<DatabaseConnectionInput> | null;
  siteInspectorOpen: boolean;
  quickJumpOpen: boolean;
  pendingCloseTabId: string | null;
  clearHistoryOpen: boolean;
  onConnDialogOpenChange: (open: boolean) => void;
  onSiteInspectorOpenChange: (open: boolean) => void;
  onQuickJumpOpenChange: (open: boolean) => void;
  onClearPendingCloseTab: () => void;
  onClearHistoryOpenChange: (open: boolean) => void;
  onOpenSiteInspector: () => void;
  onConnectionSaved: (saved: DatabaseConnection) => void;
  onConnectionDeleted: (deletedId: string) => void;
  onSiteInspectorConnectionCreated: (saved: DatabaseConnection, selectAndConnect: boolean) => void;
  onSelectConnection: (connId: string) => void;
  onEditCandidate: (draft: Partial<DatabaseConnectionInput>) => void;
  onCreateManualConnection: () => void;
  onOpenObject: (obj: DatabaseCatalogItem) => void;
  onOpenSavedQuery: (q: DatabaseSavedQuery) => void;
  onNewQuery: () => void;
  onConfirmDiscardTab: (tabId: string) => void;
  onHistoryCleared: () => void;
}

export const DatabaseWorkspaceDialogs: React.FC<DatabaseWorkspaceDialogsProps> = ({
  site,
  offlineCachedMode,
  transfers,
  connections,
  activeConnId,
  objects,
  savedQueries,
  discoveredEndpoints,
  driverInspection = null,
  connDialogOpen,
  editingConn,
  connInitialDraft,
  siteInspectorOpen,
  quickJumpOpen,
  pendingCloseTabId,
  clearHistoryOpen,
  onConnDialogOpenChange,
  onSiteInspectorOpenChange,
  onQuickJumpOpenChange,
  onClearPendingCloseTab,
  onClearHistoryOpenChange,
  onOpenSiteInspector,
  onConnectionSaved,
  onConnectionDeleted,
  onSiteInspectorConnectionCreated,
  onSelectConnection,
  onEditCandidate,
  onCreateManualConnection,
  onOpenObject,
  onOpenSavedQuery,
  onNewQuery,
  onConfirmDiscardTab,
  onHistoryCleared,
}) => {
  const { t } = useI18n();

  return (
    <>
      <DatabaseConnectionDialog
        open={connDialogOpen}
        onOpenChange={onConnDialogOpenChange}
        site={site}
        editing={editingConn}
        initialDraft={connInitialDraft}
        discoveredEndpoints={discoveredEndpoints}
        driverInspection={driverInspection}
        offlineCachedMode={offlineCachedMode}
        transfers={transfers}
        onOpenSiteInspector={onOpenSiteInspector}
        onSaved={onConnectionSaved}
        onDeleted={onConnectionDeleted}
      />

      <DatabaseSiteInspectorDialog
        open={siteInspectorOpen}
        onOpenChange={onSiteInspectorOpenChange}
        site={site}
        existingConnections={connections}
        offlineCachedMode={offlineCachedMode}
        onConnectionCreated={onSiteInspectorConnectionCreated}
        onSelectConnection={onSelectConnection}
        onEditCandidate={onEditCandidate}
        onCreateManual={onCreateManualConnection}
      />

      <DatabaseQuickJumpDialog
        open={quickJumpOpen}
        onOpenChange={onQuickJumpOpenChange}
        objects={objects}
        savedQueries={savedQueries}
        connections={connections}
        activeConnectionId={activeConnId}
        onOpenObject={onOpenObject}
        onOpenSavedQuery={onOpenSavedQuery}
        onSelectConnection={onSelectConnection}
        onNewQuery={onNewQuery}
      />

      <AlertDialog
        open={pendingCloseTabId !== null}
        onOpenChange={(open) => {
          if (!open) onClearPendingCloseTab();
        }}
      >
        <AlertDialogContent data-testid="db-unsaved-tab-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.unsaved_tab_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('db.unsaved_tab_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={onClearPendingCloseTab}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="db-unsaved-tab-discard-btn"
              onClick={() => {
                if (pendingCloseTabId) {
                  onConfirmDiscardTab(pendingCloseTabId);
                }
                onClearPendingCloseTab();
              }}
            >
              {t('db.staged_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={clearHistoryOpen} onOpenChange={onClearHistoryOpenChange}>
        <AlertDialogContent data-testid="db-clear-history-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.clear_history_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('db.clear_history_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="db-confirm-clear-history-btn"
              onClick={async () => {
                try {
                  await api.clearDatabaseHistory(site.id, true);
                  onHistoryCleared();
                } catch (err) {
                  pushToast(formatErrorHint(err), 'error');
                }
              }}
            >
              {t('db.clear_history')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
