import type { TerminalCodeOperation } from '@/components/terminal/CodeOperationsDialog';
import type { CommandIdentity } from '@/types';

export interface BlockedCommandState {
  cmd: string;
  identity: CommandIdentity;
}

export interface TerminalUiState {
  terminalMode: 'command' | 'pty';
  editingCwd: boolean;
  cwdDraft: string;
  wrapLines: boolean;
  optionsOpen: boolean;
  helpOpen: boolean;
  codeOperation: TerminalCodeOperation | null;
  opsecEnabled: boolean;
  blockedCommand: BlockedCommandState | null;
}

export type TerminalUiAction =
  | { type: 'SET_TERMINAL_MODE'; mode: 'command' | 'pty' }
  | { type: 'START_EDIT_CWD'; draft: string }
  | { type: 'SET_CWD_DRAFT'; draft: string }
  | { type: 'STOP_EDIT_CWD' }
  | { type: 'SET_WRAP_LINES'; wrap: boolean }
  | { type: 'TOGGLE_WRAP_LINES' }
  | { type: 'SET_OPTIONS_OPEN'; open: boolean }
  | { type: 'SET_HELP_OPEN'; open: boolean }
  | { type: 'SET_CODE_OPERATION'; operation: TerminalCodeOperation | null }
  | { type: 'SET_OPSEC_ENABLED'; enabled: boolean }
  | { type: 'SET_BLOCKED_COMMAND'; blocked: BlockedCommandState | null }
  | { type: 'RESET_FOR_SITE'; wrapLines: boolean };

export function createInitialTerminalUiState(wrapLines = false): TerminalUiState {
  return {
    terminalMode: 'command',
    editingCwd: false,
    cwdDraft: '',
    wrapLines,
    optionsOpen: false,
    helpOpen: false,
    codeOperation: null,
    opsecEnabled: true,
    blockedCommand: null,
  };
}

export function terminalUiReducer(
  state: TerminalUiState,
  action: TerminalUiAction
): TerminalUiState {
  switch (action.type) {
    case 'SET_TERMINAL_MODE':
      return state.terminalMode === action.mode ? state : { ...state, terminalMode: action.mode };
    case 'START_EDIT_CWD':
      return { ...state, editingCwd: true, cwdDraft: action.draft };
    case 'SET_CWD_DRAFT':
      return state.cwdDraft === action.draft ? state : { ...state, cwdDraft: action.draft };
    case 'STOP_EDIT_CWD':
      return state.editingCwd ? { ...state, editingCwd: false } : state;
    case 'SET_WRAP_LINES':
      return state.wrapLines === action.wrap ? state : { ...state, wrapLines: action.wrap };
    case 'TOGGLE_WRAP_LINES':
      return { ...state, wrapLines: !state.wrapLines };
    case 'SET_OPTIONS_OPEN':
      return state.optionsOpen === action.open ? state : { ...state, optionsOpen: action.open };
    case 'SET_HELP_OPEN':
      return state.helpOpen === action.open ? state : { ...state, helpOpen: action.open };
    case 'SET_CODE_OPERATION':
      return state.codeOperation === action.operation
        ? state
        : { ...state, codeOperation: action.operation };
    case 'SET_OPSEC_ENABLED':
      return {
        ...state,
        opsecEnabled: action.enabled,
        blockedCommand: action.enabled ? state.blockedCommand : null,
      };
    case 'SET_BLOCKED_COMMAND':
      return { ...state, blockedCommand: action.blocked };
    case 'RESET_FOR_SITE':
      return {
        ...state,
        terminalMode: 'command',
        editingCwd: false,
        wrapLines: action.wrapLines,
        blockedCommand: null,
      };
  }
}
