import { useCallback, useRef, useState } from 'react';

import { api, formatErrorHint } from '@/api';
import { pushToast } from '@/components/ui/toast';
import { usePendingAction } from '@/hooks/usePendingAction';
import { useI18n } from '@/lib/i18n';
import type { DatabaseConnection, DatabaseInspectionResult, DatabaseSession } from '@/types';

interface UseDatabaseSessionActionsOptions {
  siteId: string;
  offlineCachedMode: boolean;
  activeConnection: DatabaseConnection | null;
  session: DatabaseSession | null;
  mountedRef: React.RefObject<boolean>;
  activeConnIdRef: React.RefObject<string | null>;
  connSwitchSeqRef: React.RefObject<number>;
  activeSessionRef: React.RefObject<{ connId: string; sessionId: string; mode?: string } | null>;
  onSessionEntryUpdate: (connId: string, nextSession: DatabaseSession) => void;
  onClearConnectionError: () => void;
  onChildConnectionError: (err: unknown) => void;
}

export function useDatabaseSessionActions({
  siteId,
  offlineCachedMode,
  activeConnection,
  session,
  mountedRef,
  activeConnIdRef,
  connSwitchSeqRef,
  activeSessionRef,
  onSessionEntryUpdate,
  onClearConnectionError,
  onChildConnectionError,
}: UseDatabaseSessionActionsOptions) {
  const { t } = useI18n();
  const { pending: txBusy, run: runTxAction } = usePendingAction();
  const [inspection, setInspection] = useState<DatabaseInspectionResult | null>(null);
  const [inspectingDrivers, setInspectingDrivers] = useState(false);
  const inspectSeqRef = useRef(0);

  const handleTransactionOp = useCallback(
    async (op: 'begin' | 'commit' | 'rollback') => {
      if (!activeConnection || !session || txBusy || offlineCachedMode) return;
      const seq = connSwitchSeqRef.current;
      const targetConnId = activeConnection.id;
      const targetSessionId = session.session_id;
      await runTxAction(async () => {
        try {
          const res = await api.databaseTransaction(siteId, targetConnId, {
            op,
            session_id: targetSessionId,
            read_only: activeConnection.read_only,
          });
          if (
            seq !== connSwitchSeqRef.current ||
            activeSessionRef.current?.connId !== targetConnId ||
            (targetSessionId && activeSessionRef.current?.sessionId !== targetSessionId)
          ) {
            return;
          }
          if (res.session) {
            onSessionEntryUpdate(targetConnId, res.session);
          }
          if (
            op === 'commit' &&
            (res.ok === false ||
              res.committed === false ||
              res.outcome === 'rolled_back' ||
              Boolean(res.error_code) ||
              res.session?.transaction === 'failed')
          ) {
            pushToast(res.error_message || t('db.toast_tx_commit_rolled_back'), 'error', 4800);
            return;
          }
          if (res.ok === false || res.error_code) {
            pushToast(res.error_message || formatErrorHint(res.error_code), 'error', 4500);
            return;
          }
          onClearConnectionError();
          pushToast(
            op === 'begin'
              ? t('db.toast_tx_started')
              : op === 'commit'
                ? t('db.toast_tx_committed')
                : t('db.toast_tx_rolled_back'),
            'success'
          );
        } catch (err) {
          if (seq !== connSwitchSeqRef.current) return;
          pushToast(formatErrorHint(err), 'error', 4500);
          onChildConnectionError(err);
        }
      });
    },
    [
      activeConnection,
      activeSessionRef,
      connSwitchSeqRef,
      offlineCachedMode,
      onChildConnectionError,
      onClearConnectionError,
      onSessionEntryUpdate,
      runTxAction,
      session,
      siteId,
      t,
      txBusy,
    ]
  );

  const handleInspectDrivers = useCallback(
    async (overrideConn?: DatabaseConnection | null, overrideLibs?: string[]) => {
      if (offlineCachedMode) return;
      const targetConn = overrideConn === undefined ? activeConnection : overrideConn;
      const targetConnId = targetConn?.id ?? null;
      const libs = overrideLibs ?? targetConn?.java?.driver_libs;
      const inspectSeq = ++inspectSeqRef.current;
      setInspectingDrivers(true);
      try {
        const res = await api.inspectDatabaseDrivers(siteId, {
          engine: targetConn?.engine,
          connection_id: targetConn?.id,
          libs: libs && libs.length > 0 ? libs : undefined,
        });
        if (
          !mountedRef.current ||
          inspectSeq !== inspectSeqRef.current ||
          (targetConnId && targetConnId !== activeConnIdRef.current)
        ) {
          return;
        }
        setInspection(res.inspection);
      } catch (err) {
        if (inspectSeq !== inspectSeqRef.current) return;
        pushToast(formatErrorHint(err), 'error');
      } finally {
        if (mountedRef.current && inspectSeq === inspectSeqRef.current) {
          setInspectingDrivers(false);
        }
      }
    },
    [activeConnIdRef, activeConnection, mountedRef, offlineCachedMode, siteId]
  );

  return {
    txBusy,
    inspection,
    setInspection,
    inspectingDrivers,
    handleTransactionOp,
    handleInspectDrivers,
  };
}
