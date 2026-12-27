import type { ScriptPluginParamDraft } from '@/lib/java/javaRecipes';

export type JavaExecBusyPanelKey = 'jar' | 'jna' | 'ffm' | 'native';

export type SaveScriptDialogState =
  | { open: false }
  | {
      open: true;
      name: string;
      desc: string;
      method: string;
      params: ScriptPluginParamDraft[];
      error: string;
    };

export interface JavaExecUiState {
  historyOpen: boolean;
  envOpen: boolean;
  codeDragActive: boolean;
  autoStub: boolean;
  panelBusy: Record<JavaExecBusyPanelKey, boolean>;
  saveScriptDialog: SaveScriptDialogState;
}

export type JavaExecUiAction =
  | { type: 'SET_HISTORY_OPEN'; open: boolean }
  | { type: 'SET_ENV_OPEN'; open: boolean }
  | { type: 'SET_CODE_DRAG_ACTIVE'; active: boolean }
  | { type: 'SET_AUTO_STUB'; value: boolean }
  | { type: 'SET_PANEL_BUSY'; panel: JavaExecBusyPanelKey; busy: boolean }
  | {
      type: 'OPEN_SAVE_SCRIPT';
      name: string;
      desc: string;
      method: string;
      params: ScriptPluginParamDraft[];
    }
  | { type: 'CLOSE_SAVE_SCRIPT' }
  | { type: 'SET_SCRIPT_NAME'; value: string }
  | { type: 'SET_SCRIPT_DESC'; value: string }
  | { type: 'SET_SCRIPT_METHOD'; value: string }
  | { type: 'SET_SCRIPT_PARAMS'; params: ScriptPluginParamDraft[] }
  | { type: 'SET_SCRIPT_ERROR'; error: string };

export const INITIAL_JAVA_EXEC_UI_STATE: JavaExecUiState = {
  historyOpen: false,
  envOpen: false,
  codeDragActive: false,
  autoStub: true,
  panelBusy: {
    jar: false,
    jna: false,
    ffm: false,
    native: false,
  },
  saveScriptDialog: { open: false },
};

export function javaExecUiReducer(
  state: JavaExecUiState,
  action: JavaExecUiAction
): JavaExecUiState {
  switch (action.type) {
    case 'SET_HISTORY_OPEN':
      return state.historyOpen === action.open ? state : { ...state, historyOpen: action.open };

    case 'SET_ENV_OPEN':
      return state.envOpen === action.open ? state : { ...state, envOpen: action.open };

    case 'SET_CODE_DRAG_ACTIVE':
      return state.codeDragActive === action.active
        ? state
        : { ...state, codeDragActive: action.active };

    case 'SET_AUTO_STUB':
      return state.autoStub === action.value ? state : { ...state, autoStub: action.value };

    case 'SET_PANEL_BUSY':
      if (state.panelBusy[action.panel] === action.busy) return state;
      return {
        ...state,
        panelBusy: { ...state.panelBusy, [action.panel]: action.busy },
      };

    case 'OPEN_SAVE_SCRIPT':
      return {
        ...state,
        saveScriptDialog: {
          open: true,
          name: action.name,
          desc: action.desc,
          method: action.method,
          params: action.params,
          error: '',
        },
      };

    case 'CLOSE_SAVE_SCRIPT':
      return { ...state, saveScriptDialog: { open: false } };

    case 'SET_SCRIPT_NAME':
      if (!state.saveScriptDialog.open) return state;
      return {
        ...state,
        saveScriptDialog: { ...state.saveScriptDialog, name: action.value, error: '' },
      };

    case 'SET_SCRIPT_DESC':
      if (!state.saveScriptDialog.open) return state;
      return {
        ...state,
        saveScriptDialog: { ...state.saveScriptDialog, desc: action.value },
      };

    case 'SET_SCRIPT_METHOD':
      if (!state.saveScriptDialog.open) return state;
      return {
        ...state,
        saveScriptDialog: { ...state.saveScriptDialog, method: action.value },
      };

    case 'SET_SCRIPT_PARAMS':
      if (!state.saveScriptDialog.open) return state;
      return {
        ...state,
        saveScriptDialog: { ...state.saveScriptDialog, params: action.params },
      };

    case 'SET_SCRIPT_ERROR':
      if (!state.saveScriptDialog.open) return state;
      return {
        ...state,
        saveScriptDialog: { ...state.saveScriptDialog, error: action.error },
      };
  }
}
