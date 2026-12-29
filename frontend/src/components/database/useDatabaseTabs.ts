import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import type { SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import {
  appendTabWithCap,
  EMPTY_STAGED_MUTATIONS,
  omitRecordKeys,
  type PendingInspectorEdit,
} from '@/components/database/databaseTabHelpers';
import { getEngineMeta } from '@/components/database/dbUtils';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCatalogItem,
  DatabaseCellValue,
  DatabaseConnection,
  DatabaseHistoryEntry,
  DatabaseStagedMutation,
  DatabaseWorkspaceTab,
} from '@/types';

export { EMPTY_STAGED_MUTATIONS, type PendingInspectorEdit };

interface UseDatabaseTabsOptions {
  connections: DatabaseConnection[];
  activeConnId: string | null;
  activeConnection: DatabaseConnection | null;
  activeDatabase: string;
  activeSchema: string;
  inspectorOpen: boolean;
  onOpenInspector: () => void;
  onClearExportContext: () => void;
  onRequestPendingCloseTab: (tabId: string) => void;
  onSwitchConnection: (connId: string) => void;
}

export function useDatabaseTabs({
  connections,
  activeConnId,
  activeConnection,
  activeDatabase,
  activeSchema,
  inspectorOpen,
  onOpenInspector,
  onClearExportContext,
  onRequestPendingCloseTab,
  onSwitchConnection,
}: UseDatabaseTabsOptions) {
  const { t } = useI18n();

  const [tabs, setTabs] = useState<DatabaseWorkspaceTab[]>([]);
  const [activeTabId, setActiveTabId] = useState<string | null>(null);
  const [stagedByTab, setStagedByTab] = useState<Record<string, DatabaseStagedMutation[]>>({});
  const [failedMutationIdByTab, setFailedMutationIdByTab] = useState<Record<string, string | null>>(
    {}
  );
  const [tableEditableByTab, setTableEditableByTab] = useState<Record<string, boolean | undefined>>(
    {}
  );
  const [selectedCell, setSelectedCell] = useState<SelectedGridCell | null>(null);
  const [pendingInspectorEdit, setPendingInspectorEdit] = useState<PendingInspectorEdit | null>(
    null
  );

  const inspectorOpenTimerRef = useRef<number | null>(null);
  const queryCounterRef = useRef(1);
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;
  const activeTabIdRef = useRef(activeTabId);
  activeTabIdRef.current = activeTabId;

  const cancelDeferredInspectorOpen = useCallback(() => {
    if (inspectorOpenTimerRef.current !== null) {
      window.clearTimeout(inspectorOpenTimerRef.current);
      inspectorOpenTimerRef.current = null;
    }
  }, []);

  useEffect(() => cancelDeferredInspectorOpen, [cancelDeferredInspectorOpen]);

  const clearSelectionState = useCallback(() => {
    setSelectedCell(null);
    setPendingInspectorEdit(null);
    onClearExportContext();
  }, [onClearExportContext]);

  const handleSelectGridCell = useCallback(
    (cell: SelectedGridCell | null) => {
      setSelectedCell(cell);
      cancelDeferredInspectorOpen();
      const isCompactViewport = typeof window !== 'undefined' && window.innerWidth < 1400;
      if (cell && !inspectorOpen && !isCompactViewport) {
        // Defer auto-open by 180ms so double-click inline editing cancels before columns shift.
        inspectorOpenTimerRef.current = window.setTimeout(() => {
          inspectorOpenTimerRef.current = null;
          onOpenInspector();
        }, 180);
      }
    },
    [cancelDeferredInspectorOpen, inspectorOpen, onOpenInspector]
  );

  const activeTab = useMemo(
    () => tabs.find((tb) => tb.id === activeTabId) ?? null,
    [activeTabId, tabs]
  );

  const activeTabConnection = useMemo(
    () => (activeTab ? (connections.find((c) => c.id === activeTab.connectionId) ?? null) : null),
    [activeTab, connections]
  );

  const dirtyTabIds = useMemo(() => {
    const set = new Set<string>();
    for (const [tid, list] of Object.entries(stagedByTab)) {
      if (list.length > 0) set.add(tid);
    }
    return set;
  }, [stagedByTab]);

  const alignActiveTabForConnection = useCallback((connId: string) => {
    const curTab = tabsRef.current.find((tb) => tb.id === activeTabIdRef.current);
    if (curTab && curTab.connectionId !== connId) {
      const nextQueryTab =
        tabsRef.current.find((tb) => tb.connectionId === connId && tb.kind === 'query') ?? null;
      setActiveTabId(nextQueryTab?.id ?? null);
    }
  }, []);

  const handleActivateTab = useCallback(
    (tb: DatabaseWorkspaceTab) => {
      if (tb.id !== activeTabIdRef.current) {
        clearSelectionState();
      }
      setActiveTabId(tb.id);
      if (
        tb.connectionId &&
        tb.connectionId !== activeConnId &&
        connections.some((c) => c.id === tb.connectionId)
      ) {
        onSwitchConnection(tb.connectionId);
      }
    },
    [activeConnId, clearSelectionState, connections, onSwitchConnection]
  );

  const handleOpenObjectTab = useCallback(
    (obj: DatabaseCatalogItem, pinned: boolean) => {
      if (!activeConnection) return;
      const targetDb = obj.database || activeDatabase || '';
      const targetSchema = obj.schema || activeSchema || '';
      const targetType = obj.type || 'table';
      const existing = tabs.find(
        (tb) =>
          tb.kind === 'table' &&
          tb.connectionId === activeConnection.id &&
          (tb.database || '') === targetDb &&
          (tb.schema || '') === targetSchema &&
          tb.objectType === targetType &&
          tb.table === obj.name
      );
      if (existing) {
        if (existing.id !== activeTabIdRef.current) {
          clearSelectionState();
        }
        setActiveTabId(existing.id);
        if (pinned && !existing.pinned) {
          setTabs((prev) =>
            prev.map((tb) => (tb.id === existing.id ? { ...tb, pinned: true } : tb))
          );
        }
        return;
      }

      const newTab: DatabaseWorkspaceTab = {
        id: `tbl-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        kind: 'table',
        title: obj.name,
        pinned,
        connectionId: activeConnection.id,
        database: targetDb || undefined,
        schema: targetSchema || undefined,
        table: obj.name,
        objectType: targetType,
        subView: 'data',
      };

      clearSelectionState();
      setTabs((prev) => {
        if (!pinned) {
          const previewIdx = prev.findIndex(
            (tb) => tb.kind === 'table' && !tb.pinned && tb.connectionId === activeConnection.id
          );
          if (previewIdx >= 0 && !dirtyTabIds.has(prev[previewIdx].id)) {
            const next = [...prev];
            next[previewIdx] = newTab;
            return next;
          }
        }
        return appendTabWithCap(prev, newTab, dirtyTabIds, activeTabIdRef.current);
      });
      setActiveTabId(newTab.id);
    },
    [activeConnection, activeDatabase, activeSchema, clearSelectionState, dirtyTabIds, tabs]
  );

  const handleOpenNewQueryTab = useCallback(
    (
      initialSql?: string,
      title?: string,
      savedQueryId?: string,
      historyEntry?: DatabaseHistoryEntry
    ) => {
      const connId =
        historyEntry?.connection_id || activeConnection?.id || connections[0]?.id || '';
      const targetConn = connections.find((c) => c.id === connId) ?? activeConnection ?? null;
      const effectiveSql =
        initialSql !== undefined
          ? initialSql
          : targetConn
            ? getEngineMeta(targetConn.engine).defaultSql
            : '';
      const num = queryCounterRef.current++;
      const tab: DatabaseWorkspaceTab = {
        id: `qry-${Date.now()}-${num}`,
        kind: 'query',
        title: title || t('db.query_tab_default', { index: num }),
        pinned: true,
        connectionId: connId,
        database: activeDatabase || undefined,
        schema: activeSchema || undefined,
        sql: effectiveSql,
        savedQueryId,
        initialHistoryEntry: historyEntry,
        isDefaultTitle: !title,
      };
      clearSelectionState();
      setTabs((prev) => appendTabWithCap(prev, tab, dirtyTabIds, activeTabIdRef.current));
      setActiveTabId(tab.id);
      if (connId && connId !== activeConnId && connections.some((c) => c.id === connId)) {
        onSwitchConnection(connId);
      }
    },
    [
      activeConnId,
      activeConnection,
      activeDatabase,
      activeSchema,
      clearSelectionState,
      connections,
      dirtyTabIds,
      onSwitchConnection,
      t,
    ]
  );

  const commitCloseTab = useCallback(
    (tabId: string) => {
      setTabs((prev) => {
        const idx = prev.findIndex((tb) => tb.id === tabId);
        const next = prev.filter((tb) => tb.id !== tabId);
        if (activeTabId === tabId) {
          const sameConnTabs = activeConnId
            ? next.filter((tb) => tb.connectionId === activeConnId)
            : next;
          const fallback =
            (sameConnTabs.length > 0
              ? (sameConnTabs[Math.min(Math.max(0, idx - 1), sameConnTabs.length - 1)] ??
                sameConnTabs[0])
              : null) ?? null;
          setActiveTabId(fallback?.id ?? null);
          clearSelectionState();
        }
        return next;
      });
      setStagedByTab((prev) => omitRecordKeys(prev, [tabId]));
      setFailedMutationIdByTab((prev) => omitRecordKeys(prev, [tabId]));
      setTableEditableByTab((prev) => omitRecordKeys(prev, [tabId]));
    },
    [activeConnId, activeTabId, clearSelectionState]
  );

  const handleRequestCloseTab = useCallback(
    (tabId: string) => {
      if (dirtyTabIds.has(tabId)) {
        onRequestPendingCloseTab(tabId);
        return;
      }
      commitCloseTab(tabId);
    },
    [commitCloseTab, dirtyTabIds, onRequestPendingCloseTab]
  );

  const handleCloseCleanTabs = useCallback(
    (keepTabId?: string | null) => {
      const currentTabs = tabsRef.current;
      const toRemove = new Set<string>();
      let keptDirtyCount = 0;
      for (const tb of currentTabs) {
        if (keepTabId && tb.id === keepTabId) continue;
        if (dirtyTabIds.has(tb.id)) {
          keptDirtyCount++;
          continue;
        }
        toRemove.add(tb.id);
      }
      if (toRemove.size > 0) {
        setTabs((prev) => {
          const next = prev.filter((tb) => !toRemove.has(tb.id));
          if (activeTabIdRef.current && toRemove.has(activeTabIdRef.current)) {
            setActiveTabId(
              keepTabId && next.some((tb) => tb.id === keepTabId)
                ? keepTabId
                : (next[0]?.id ?? null)
            );
            clearSelectionState();
          }
          return next;
        });
        setFailedMutationIdByTab((prev) => omitRecordKeys(prev, toRemove));
        setTableEditableByTab((prev) => omitRecordKeys(prev, toRemove));
      }
      if (keptDirtyCount > 0) {
        pushToast(t('db.toast_dirty_tabs_kept', { count: keptDirtyCount }), 'info');
      }
    },
    [clearSelectionState, dirtyTabIds, t]
  );

  const pinTab = useCallback((tabId: string) => {
    setTabs((prev) => prev.map((tb) => (tb.id === tabId ? { ...tb, pinned: true } : tb)));
  }, []);

  const updateTableSubView = useCallback(
    (tabId: string, subView: Extract<DatabaseWorkspaceTab, { kind: 'table' }>['subView']) => {
      setTabs((prev) =>
        prev.map((tb) => (tb.id === tabId && tb.kind === 'table' ? { ...tb, subView } : tb))
      );
    },
    []
  );

  const updateQuerySql = useCallback((tabId: string, nextSql: string) => {
    setTabs((prev) =>
      prev.map((tb) => (tb.id === tabId && tb.kind === 'query' ? { ...tb, sql: nextSql } : tb))
    );
  }, []);

  const updateQueryTitle = useCallback((tabId: string, nextTitle: string) => {
    const trimmed = nextTitle.trim();
    if (!trimmed) return;
    setTabs((prev) =>
      prev.map((tb) =>
        tb.id === tabId && tb.kind === 'query' && tb.isDefaultTitle
          ? { ...tb, title: trimmed, isDefaultTitle: false }
          : tb
      )
    );
  }, []);

  const syncSelectedGridCell = useCallback((tabId: string, nextCell: SelectedGridCell | null) => {
    setSelectedCell((prev) => {
      if (!prev || prev.tabId !== tabId) return prev;
      return nextCell;
    });
  }, []);

  const updateStagedMutations = useCallback(
    (
      tabId: string,
      updater:
        | DatabaseStagedMutation[]
        | ((prev: DatabaseStagedMutation[]) => DatabaseStagedMutation[])
    ) => {
      setStagedByTab((prev) => {
        const cur = prev[tabId] ?? EMPTY_STAGED_MUTATIONS;
        const next = typeof updater === 'function' ? updater(cur) : updater;
        if (next.length === 0) {
          if (!(tabId in prev)) return prev;
          const copy = { ...prev };
          delete copy[tabId];
          return copy;
        }
        return { ...prev, [tabId]: next };
      });
    },
    []
  );

  const updateFailedMutationId = useCallback((tabId: string, id: string | null) => {
    setFailedMutationIdByTab((prev) => {
      if (id === null) {
        if (!(tabId in prev)) return prev;
        const copy = { ...prev };
        delete copy[tabId];
        return copy;
      }
      return { ...prev, [tabId]: id };
    });
  }, []);

  const updateTableEditable = useCallback((tabId: string, canEdit: boolean) => {
    setTableEditableByTab((prev) =>
      prev[tabId] === canEdit ? prev : { ...prev, [tabId]: canEdit }
    );
  }, []);

  const handleEditInspectorField = useCallback(
    (tabId: string, cell: SelectedGridCell, colName: string, nextValue: DatabaseCellValue) => {
      setPendingInspectorEdit({
        nonce: Date.now(),
        tabId,
        rowKey: cell.rowKey,
        rowIndex: cell.rowIndex,
        mutationId: cell.mutationId,
        colName,
        value: nextValue,
      });
      setSelectedCell((prev) =>
        prev && prev.tabId === tabId
          ? {
              ...prev,
              value: prev.column.name === colName ? nextValue : prev.value,
              row: { ...prev.row, [colName]: nextValue },
            }
          : prev
      );
    },
    []
  );

  const cleanupTabsForDeletedConnection = useCallback(
    (deletedId: string, noConnectionsRemaining = false) => {
      const removedTabIds = new Set(
        tabsRef.current
          .filter((tb) => noConnectionsRemaining || tb.connectionId === deletedId)
          .map((tb) => tb.id)
      );
      setTabs((prev) => {
        const next = noConnectionsRemaining
          ? []
          : prev.filter((tb) => tb.connectionId !== deletedId);
        if (
          noConnectionsRemaining ||
          (activeTabIdRef.current && removedTabIds.has(activeTabIdRef.current))
        ) {
          setActiveTabId(next[0]?.id ?? null);
          clearSelectionState();
        }
        return next;
      });
      if (removedTabIds.size > 0) {
        setStagedByTab((prev) => omitRecordKeys(prev, removedTabIds));
        setFailedMutationIdByTab((prev) => omitRecordKeys(prev, removedTabIds));
        setTableEditableByTab((prev) => omitRecordKeys(prev, removedTabIds));
      }
    },
    [clearSelectionState]
  );

  return {
    tabs,
    activeTabId,
    activeTab,
    activeTabConnection,
    stagedByTab,
    failedMutationIdByTab,
    tableEditableByTab,
    dirtyTabIds,
    selectedCell,
    pendingInspectorEdit,
    cancelDeferredInspectorOpen,
    clearSelectionState,
    handleSelectGridCell,
    syncSelectedGridCell,
    alignActiveTabForConnection,
    handleActivateTab,
    handleOpenObjectTab,
    handleOpenNewQueryTab,
    commitCloseTab,
    handleRequestCloseTab,
    handleCloseCleanTabs,
    pinTab,
    updateTableSubView,
    updateQuerySql,
    updateQueryTitle,
    updateStagedMutations,
    updateFailedMutationId,
    updateTableEditable,
    handleEditInspectorField,
    cleanupTabsForDeletedConnection,
  };
}
