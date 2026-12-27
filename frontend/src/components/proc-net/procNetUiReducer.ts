import type { InspectorHistoryBackEntry } from '@/components/proc-net/SelectedProcessInspector';
import type { ProcessEntry } from '@/types';

export interface ScrollTargetState {
  pane: 'proc' | 'port' | 'both';
  pid: number;
  seq: number;
}

export interface ProcNetUiState {
  profileExpanded: boolean;
  helpPopoverOpen: boolean;
  warningsExpanded: boolean;
  warningsDismissed: boolean;
  filterProcByLinked: boolean;
  filterPortByLinked: boolean;
  selectedPid: number | null;
  selectedExitedProc: ProcessEntry | null;
  pidHistoryStack: InspectorHistoryBackEntry[];
  scrollTarget: ScrollTargetState | null;
  compactActivePane: 'proc' | 'port';
  focusedProcRowKey: string | null;
  focusedPortId: string | null;
}

export type ProcNetUiAction =
  | { type: 'SET_PROFILE_EXPANDED'; expanded: boolean }
  | { type: 'SET_HELP_POPOVER_OPEN'; open: boolean }
  | { type: 'TOGGLE_WARNINGS_EXPANDED' }
  | { type: 'SET_WARNINGS_DISMISSED'; dismissed: boolean }
  | { type: 'SET_FILTER_PROC_BY_LINKED'; enabled: boolean }
  | { type: 'SET_FILTER_PORT_BY_LINKED'; enabled: boolean }
  | { type: 'SET_COMPACT_ACTIVE_PANE'; pane: 'proc' | 'port' }
  | { type: 'SET_FOCUSED_PROC_ROW_KEY'; key: string | null }
  | { type: 'SET_FOCUSED_PORT_ID'; id: string | null }
  | { type: 'SET_SCROLL_TARGET'; target: { pane: 'proc' | 'port' | 'both'; pid: number } | null }
  | {
      type: 'APPLY_SNAPSHOT_RESET';
      nextSelectedPid: number | null;
      resetLinkedFilters: boolean;
    }
  | { type: 'SELECT_ACTIVE_PID'; pid: number; pane: 'proc' | 'port'; focusProcRow?: boolean }
  | { type: 'TOGGLE_EXITED_PROC'; proc: ProcessEntry }
  | { type: 'JUMP_TO_PID'; pid: number; prevEntry?: InspectorHistoryBackEntry | null }
  | { type: 'JUMP_BACK' }
  | { type: 'CLEAR_LINK' };

export function createInitialProcNetUiState(): ProcNetUiState {
  return {
    profileExpanded: false,
    helpPopoverOpen: false,
    warningsExpanded: false,
    warningsDismissed: false,
    filterProcByLinked: false,
    filterPortByLinked: false,
    selectedPid: null,
    selectedExitedProc: null,
    pidHistoryStack: [],
    scrollTarget: null,
    compactActivePane: 'proc',
    focusedProcRowKey: null,
    focusedPortId: null,
  };
}

export function procNetUiReducer(state: ProcNetUiState, action: ProcNetUiAction): ProcNetUiState {
  switch (action.type) {
    case 'SET_PROFILE_EXPANDED':
      return state.profileExpanded === action.expanded
        ? state
        : { ...state, profileExpanded: action.expanded };
    case 'SET_HELP_POPOVER_OPEN':
      return state.helpPopoverOpen === action.open
        ? state
        : { ...state, helpPopoverOpen: action.open };
    case 'TOGGLE_WARNINGS_EXPANDED':
      return { ...state, warningsExpanded: !state.warningsExpanded };
    case 'SET_WARNINGS_DISMISSED':
      return state.warningsDismissed === action.dismissed
        ? state
        : { ...state, warningsDismissed: action.dismissed };
    case 'SET_FILTER_PROC_BY_LINKED':
      return state.filterProcByLinked === action.enabled
        ? state
        : { ...state, filterProcByLinked: action.enabled };
    case 'SET_FILTER_PORT_BY_LINKED':
      return state.filterPortByLinked === action.enabled
        ? state
        : { ...state, filterPortByLinked: action.enabled };
    case 'SET_COMPACT_ACTIVE_PANE':
      return state.compactActivePane === action.pane
        ? state
        : { ...state, compactActivePane: action.pane };
    case 'SET_FOCUSED_PROC_ROW_KEY':
      return state.focusedProcRowKey === action.key
        ? state
        : { ...state, focusedProcRowKey: action.key };
    case 'SET_FOCUSED_PORT_ID':
      return state.focusedPortId === action.id ? state : { ...state, focusedPortId: action.id };
    case 'SET_SCROLL_TARGET':
      return {
        ...state,
        scrollTarget: action.target
          ? {
              pane: action.target.pane,
              pid: action.target.pid,
              seq: (state.scrollTarget?.seq ?? 0) + 1,
            }
          : null,
      };
    case 'APPLY_SNAPSHOT_RESET':
      return {
        ...state,
        selectedPid: action.nextSelectedPid,
        filterProcByLinked: action.resetLinkedFilters ? false : state.filterProcByLinked,
        filterPortByLinked: action.resetLinkedFilters ? false : state.filterPortByLinked,
        selectedExitedProc: null,
        pidHistoryStack: [],
        warningsExpanded: false,
        warningsDismissed: false,
        scrollTarget: null,
      };
    case 'SELECT_ACTIVE_PID':
      return {
        ...state,
        selectedPid: action.pid,
        selectedExitedProc: null,
        pidHistoryStack: [],
        focusedProcRowKey: action.focusProcRow ? `a:${action.pid}` : state.focusedProcRowKey,
        scrollTarget: {
          pane: action.pane,
          pid: action.pid,
          seq: (state.scrollTarget?.seq ?? 0) + 1,
        },
      };
    case 'TOGGLE_EXITED_PROC': {
      const same =
        state.selectedExitedProc?.pid === action.proc.pid &&
        state.selectedExitedProc?.name === action.proc.name;
      return {
        ...state,
        selectedPid: null,
        pidHistoryStack: [],
        filterProcByLinked: false,
        filterPortByLinked: false,
        focusedProcRowKey: `e:${action.proc.pid}:${action.proc.name}`,
        selectedExitedProc: same ? null : action.proc,
      };
    }
    case 'JUMP_TO_PID':
      return {
        ...state,
        selectedExitedProc: null,
        pidHistoryStack: action.prevEntry
          ? [...state.pidHistoryStack.slice(-9), action.prevEntry]
          : state.pidHistoryStack,
        selectedPid: action.pid,
        focusedProcRowKey: `a:${action.pid}`,
        scrollTarget: {
          pane: 'both',
          pid: action.pid,
          seq: (state.scrollTarget?.seq ?? 0) + 1,
        },
      };
    case 'JUMP_BACK': {
      if (state.pidHistoryStack.length === 0) return state;
      const last = state.pidHistoryStack[state.pidHistoryStack.length - 1];
      return {
        ...state,
        pidHistoryStack: state.pidHistoryStack.slice(0, -1),
        selectedPid: last.pid,
        focusedProcRowKey: `a:${last.pid}`,
        scrollTarget: {
          pane: 'both',
          pid: last.pid,
          seq: (state.scrollTarget?.seq ?? 0) + 1,
        },
      };
    }
    case 'CLEAR_LINK':
      return {
        ...state,
        selectedPid: null,
        selectedExitedProc: null,
        pidHistoryStack: [],
        filterProcByLinked: false,
        filterPortByLinked: false,
      };
  }
}
