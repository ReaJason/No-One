import type { ExportRequestContext } from '@/components/database/DatabaseExportPopover';
import type { DatabaseInspectorTab } from '@/components/database/DatabaseInspectorPane';
import type { DatabaseConnection, DatabaseConnectionInput, SiteDatabasePreferences } from '@/types';

export const DEFAULT_SIDEBAR_WIDTH = 248;
export const DEFAULT_INSPECTOR_WIDTH = 320;

export interface DatabaseUiState {
  sidebarOpen: boolean;
  sidebarWidth: number;
  inspectorOpen: boolean;
  inspectorWidth: number;
  inspectorTab: DatabaseInspectorTab;
  querySplitRatio: number;
  connDialogOpen: boolean;
  editingConn: DatabaseConnection | null;
  connInitialDraft: Partial<DatabaseConnectionInput> | null;
  siteInspectorOpen: boolean;
  quickJumpOpen: boolean;
  exportPopoverOpen: boolean;
  exportContext: ExportRequestContext | null;
  clearHistoryOpen: boolean;
  pendingCloseTabId: string | null;
}

export type DatabaseUiAction =
  | { type: 'TOGGLE_SIDEBAR' }
  | { type: 'SET_SIDEBAR_OPEN'; open: boolean }
  | { type: 'SET_SIDEBAR_WIDTH'; width: number }
  | { type: 'TOGGLE_INSPECTOR' }
  | { type: 'SET_INSPECTOR_OPEN'; open: boolean }
  | { type: 'SET_INSPECTOR_WIDTH'; width: number }
  | { type: 'SET_INSPECTOR_TAB'; tab: DatabaseInspectorTab }
  | { type: 'OPEN_DIAGNOSTICS' }
  | { type: 'SET_QUERY_SPLIT_RATIO'; ratio: number }
  | {
      type: 'OPEN_CONN_DIALOG';
      editing?: DatabaseConnection | null;
      initialDraft?: Partial<DatabaseConnectionInput> | null;
    }
  | { type: 'SET_CONN_DIALOG_OPEN'; open: boolean }
  | { type: 'SET_SITE_INSPECTOR_OPEN'; open: boolean }
  | { type: 'SET_QUICK_JUMP_OPEN'; open: boolean }
  | { type: 'TOGGLE_QUICK_JUMP' }
  | { type: 'SET_EXPORT_POPOVER_OPEN'; open: boolean }
  | { type: 'SET_EXPORT_CONTEXT'; context: ExportRequestContext | null }
  | { type: 'REQUEST_EXPORT'; context: ExportRequestContext }
  | { type: 'SET_CLEAR_HISTORY_OPEN'; open: boolean }
  | { type: 'SET_PENDING_CLOSE_TAB'; tabId: string | null };

export function normalizeQuerySplitRatio(raw?: number): number {
  if (typeof raw !== 'number' || Number.isNaN(raw)) return 0.42;
  return raw > 1 ? Math.min(0.8, Math.max(0.2, raw / 100)) : Math.min(0.8, Math.max(0.2, raw));
}

export function createInitialDatabaseUiState(
  preferences?: SiteDatabasePreferences
): DatabaseUiState {
  const isCompactViewport = typeof window !== 'undefined' && window.innerWidth < 1400;
  return {
    sidebarOpen: preferences?.sidebar_open ?? true,
    sidebarWidth: preferences?.sidebar_width ?? DEFAULT_SIDEBAR_WIDTH,
    inspectorOpen: isCompactViewport ? false : (preferences?.inspector_open ?? false),
    inspectorWidth: preferences?.inspector_width ?? DEFAULT_INSPECTOR_WIDTH,
    inspectorTab: 'record',
    querySplitRatio: normalizeQuerySplitRatio(preferences?.query_split_ratio),
    connDialogOpen: false,
    editingConn: null,
    connInitialDraft: null,
    siteInspectorOpen: false,
    quickJumpOpen: false,
    exportPopoverOpen: false,
    exportContext: null,
    clearHistoryOpen: false,
    pendingCloseTabId: null,
  };
}

export function databaseUiReducer(
  state: DatabaseUiState,
  action: DatabaseUiAction
): DatabaseUiState {
  switch (action.type) {
    case 'TOGGLE_SIDEBAR':
      return { ...state, sidebarOpen: !state.sidebarOpen };
    case 'SET_SIDEBAR_OPEN':
      return state.sidebarOpen === action.open ? state : { ...state, sidebarOpen: action.open };
    case 'SET_SIDEBAR_WIDTH':
      return state.sidebarWidth === action.width ? state : { ...state, sidebarWidth: action.width };
    case 'TOGGLE_INSPECTOR':
      return { ...state, inspectorOpen: !state.inspectorOpen };
    case 'SET_INSPECTOR_OPEN':
      return state.inspectorOpen === action.open ? state : { ...state, inspectorOpen: action.open };
    case 'SET_INSPECTOR_WIDTH':
      return state.inspectorWidth === action.width
        ? state
        : { ...state, inspectorWidth: action.width };
    case 'SET_INSPECTOR_TAB':
      return state.inspectorTab === action.tab ? state : { ...state, inspectorTab: action.tab };
    case 'OPEN_DIAGNOSTICS':
      return { ...state, inspectorOpen: true, inspectorTab: 'diagnostics' };
    case 'SET_QUERY_SPLIT_RATIO':
      return state.querySplitRatio === action.ratio
        ? state
        : { ...state, querySplitRatio: action.ratio };
    case 'OPEN_CONN_DIALOG':
      return {
        ...state,
        connDialogOpen: true,
        editingConn: action.editing ?? null,
        connInitialDraft: action.initialDraft ?? null,
      };
    case 'SET_CONN_DIALOG_OPEN':
      return {
        ...state,
        connDialogOpen: action.open,
        connInitialDraft: action.open ? state.connInitialDraft : null,
      };
    case 'SET_SITE_INSPECTOR_OPEN':
      return state.siteInspectorOpen === action.open
        ? state
        : { ...state, siteInspectorOpen: action.open };
    case 'SET_QUICK_JUMP_OPEN':
      return state.quickJumpOpen === action.open ? state : { ...state, quickJumpOpen: action.open };
    case 'TOGGLE_QUICK_JUMP':
      return { ...state, quickJumpOpen: !state.quickJumpOpen };
    case 'SET_EXPORT_POPOVER_OPEN':
      return {
        ...state,
        exportPopoverOpen: action.open,
        exportContext: action.open ? state.exportContext : null,
      };
    case 'SET_EXPORT_CONTEXT':
      return { ...state, exportContext: action.context };
    case 'REQUEST_EXPORT':
      return {
        ...state,
        exportContext: action.context,
        exportPopoverOpen: true,
      };
    case 'SET_CLEAR_HISTORY_OPEN':
      return state.clearHistoryOpen === action.open
        ? state
        : { ...state, clearHistoryOpen: action.open };
    case 'SET_PENDING_CLOSE_TAB':
      return state.pendingCloseTabId === action.tabId
        ? state
        : { ...state, pendingCloseTabId: action.tabId };
  }
}
