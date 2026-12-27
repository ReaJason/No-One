import type { FileManagerSubView, SiteTab } from '../../types.ts';

export type PendingTabSwitch =
  | { kind: 'tab'; tab: SiteTab; filesView?: FileManagerSubView }
  | { kind: 'cached'; keepProbingInBackground: boolean };

export interface WorkspaceUiState {
  quickOpen: boolean;
  inspectorOpen: boolean;
  inspectorError: string;
  shortcutPeekVisible: boolean;
  settingsOpen: boolean;
  siteDeleted: boolean;
  pendingTabSwitch: PendingTabSwitch | null;
}

export type WorkspaceUiAction =
  | { type: 'SET_QUICK_OPEN'; open: boolean }
  | { type: 'TOGGLE_QUICK_OPEN' }
  | { type: 'SET_INSPECTOR_OPEN'; open: boolean }
  | { type: 'TOGGLE_INSPECTOR_OPEN' }
  | { type: 'SET_INSPECTOR_ERROR'; error: string }
  | { type: 'SET_SHORTCUT_PEEK_VISIBLE'; visible: boolean }
  | { type: 'SET_SETTINGS_OPEN'; open: boolean }
  | { type: 'SET_SITE_DELETED'; deleted: boolean }
  | { type: 'SET_PENDING_TAB_SWITCH'; next: PendingTabSwitch | null }
  | { type: 'RESET_FOR_SITE_CHANGE' };

export function createInitialWorkspaceUiState(): WorkspaceUiState {
  return {
    quickOpen: false,
    inspectorOpen: false,
    inspectorError: '',
    shortcutPeekVisible: false,
    settingsOpen: false,
    siteDeleted: false,
    pendingTabSwitch: null,
  };
}

export function workspaceUiReducer(
  state: WorkspaceUiState,
  action: WorkspaceUiAction
): WorkspaceUiState {
  switch (action.type) {
    case 'SET_QUICK_OPEN':
      return state.quickOpen === action.open ? state : { ...state, quickOpen: action.open };
    case 'TOGGLE_QUICK_OPEN':
      return { ...state, quickOpen: !state.quickOpen };
    case 'SET_INSPECTOR_OPEN':
      return state.inspectorOpen === action.open ? state : { ...state, inspectorOpen: action.open };
    case 'TOGGLE_INSPECTOR_OPEN':
      return { ...state, inspectorOpen: !state.inspectorOpen };
    case 'SET_INSPECTOR_ERROR':
      return state.inspectorError === action.error
        ? state
        : { ...state, inspectorError: action.error };
    case 'SET_SHORTCUT_PEEK_VISIBLE':
      return state.shortcutPeekVisible === action.visible
        ? state
        : { ...state, shortcutPeekVisible: action.visible };
    case 'SET_SETTINGS_OPEN':
      return state.settingsOpen === action.open ? state : { ...state, settingsOpen: action.open };
    case 'SET_SITE_DELETED':
      return state.siteDeleted === action.deleted
        ? state
        : { ...state, siteDeleted: action.deleted };
    case 'SET_PENDING_TAB_SWITCH':
      return state.pendingTabSwitch === action.next
        ? state
        : { ...state, pendingTabSwitch: action.next };
    case 'RESET_FOR_SITE_CHANGE':
      return {
        ...state,
        siteDeleted: false,
        pendingTabSwitch: null,
        inspectorError: '',
      };
  }
}
