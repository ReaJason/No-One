import type { UploadConflict } from '../../hooks/useSiteTransfers.ts';
import {
  DEFAULT_TRANSFER_SETTINGS,
  normalizeTransferSettings,
} from '../../lib/transferSettings.ts';
import type { FileTransferSettings, FileTransferTask, TransferDestination } from '../../types.ts';

export type TransferDialogState =
  | { kind: 'none' }
  | {
      kind: 'upload';
      targetDir: string;
      files: File[];
      rejectedNames: string[];
      overwrite: boolean;
      overrideEnabled: boolean;
      overrideSettings: FileTransferSettings;
    }
  | {
      kind: 'download';
      remotePath: string;
      destination: Exclude<TransferDestination, 'remote'>;
      saveAs: string;
      overrideEnabled: boolean;
      overrideSettings: FileTransferSettings;
    }
  | { kind: 'delete-task'; task: FileTransferTask }
  | { kind: 'delete-selected' }
  | { kind: 'clear-finished' }
  | { kind: 'upload-conflict'; conflict: UploadConflict };

export interface TransferUiState {
  settingsExpanded: boolean;
  dialog: TransferDialogState;
}

export type TransferUiAction =
  | { type: 'TOGGLE_SETTINGS' }
  | { type: 'OPEN_UPLOAD'; targetDir: string; baseSettings?: FileTransferSettings }
  | { type: 'SET_UPLOAD_TARGET_DIR'; value: string }
  | { type: 'MERGE_UPLOAD_FILES'; valid: File[]; rejected: string[] }
  | { type: 'REMOVE_UPLOAD_FILE'; index: number }
  | { type: 'SET_UPLOAD_OVERWRITE'; value: boolean }
  | { type: 'SET_DIALOG_OVERRIDE_ENABLED'; value: boolean }
  | { type: 'PATCH_DIALOG_OVERRIDE_SETTINGS'; patch: Partial<FileTransferSettings> }
  | { type: 'OPEN_DOWNLOAD'; remotePath: string; baseSettings?: FileTransferSettings }
  | { type: 'SET_DOWNLOAD_REMOTE_PATH'; value: string }
  | { type: 'SET_DOWNLOAD_DESTINATION'; value: Exclude<TransferDestination, 'remote'> }
  | { type: 'SET_DOWNLOAD_SAVE_AS'; value: string }
  | { type: 'OPEN_DELETE_TASK'; task: FileTransferTask }
  | { type: 'OPEN_DELETE_SELECTED' }
  | { type: 'OPEN_CLEAR_FINISHED' }
  | { type: 'OPEN_UPLOAD_CONFLICT'; conflict: UploadConflict }
  | { type: 'CLOSE_DIALOG'; expectedKind?: TransferDialogState['kind'] };

export const INITIAL_TRANSFER_UI_STATE: TransferUiState = {
  settingsExpanded: false,
  dialog: { kind: 'none' },
};

export function transferUiReducer(
  state: TransferUiState,
  action: TransferUiAction
): TransferUiState {
  switch (action.type) {
    case 'TOGGLE_SETTINGS':
      return { ...state, settingsExpanded: !state.settingsExpanded };

    case 'OPEN_UPLOAD': {
      const base = normalizeTransferSettings(action.baseSettings ?? DEFAULT_TRANSFER_SETTINGS);
      return {
        ...state,
        dialog: {
          kind: 'upload',
          targetDir: action.targetDir,
          files: [],
          rejectedNames: [],
          overwrite: base.conflictPolicy === 'overwrite',
          overrideEnabled: false,
          overrideSettings: base,
        },
      };
    }

    case 'SET_UPLOAD_TARGET_DIR':
      if (state.dialog.kind !== 'upload') return state;
      return { ...state, dialog: { ...state.dialog, targetDir: action.value } };

    case 'MERGE_UPLOAD_FILES': {
      if (state.dialog.kind !== 'upload') return state;
      let files = state.dialog.files;
      if (action.valid.length > 0) {
        const seen = new Set(files.map((f) => `${f.name}:${f.size}:${f.lastModified}`));
        const merged = [...files];
        for (const file of action.valid) {
          const key = `${file.name}:${file.size}:${file.lastModified}`;
          if (!seen.has(key)) {
            seen.add(key);
            merged.push(file);
          }
        }
        files = merged;
      }
      return {
        ...state,
        dialog: { ...state.dialog, files, rejectedNames: action.rejected },
      };
    }

    case 'REMOVE_UPLOAD_FILE':
      if (state.dialog.kind !== 'upload') return state;
      return {
        ...state,
        dialog: {
          ...state.dialog,
          files: state.dialog.files.filter((_, idx) => idx !== action.index),
        },
      };

    case 'SET_UPLOAD_OVERWRITE':
      if (state.dialog.kind !== 'upload') return state;
      return { ...state, dialog: { ...state.dialog, overwrite: action.value } };

    case 'SET_DIALOG_OVERRIDE_ENABLED':
      if (state.dialog.kind !== 'upload' && state.dialog.kind !== 'download') return state;
      return { ...state, dialog: { ...state.dialog, overrideEnabled: action.value } };

    case 'PATCH_DIALOG_OVERRIDE_SETTINGS':
      if (state.dialog.kind !== 'upload' && state.dialog.kind !== 'download') return state;
      return {
        ...state,
        dialog: {
          ...state.dialog,
          overrideSettings: normalizeTransferSettings({
            ...state.dialog.overrideSettings,
            ...action.patch,
          }),
        },
      };

    case 'OPEN_DOWNLOAD': {
      const base = normalizeTransferSettings(action.baseSettings ?? DEFAULT_TRANSFER_SETTINGS);
      return {
        ...state,
        dialog: {
          kind: 'download',
          remotePath: action.remotePath,
          destination: 'workspace',
          saveAs: '',
          overrideEnabled: false,
          overrideSettings: base,
        },
      };
    }

    case 'SET_DOWNLOAD_REMOTE_PATH':
      if (state.dialog.kind !== 'download') return state;
      return { ...state, dialog: { ...state.dialog, remotePath: action.value } };

    case 'SET_DOWNLOAD_DESTINATION':
      if (state.dialog.kind !== 'download') return state;
      return { ...state, dialog: { ...state.dialog, destination: action.value } };

    case 'SET_DOWNLOAD_SAVE_AS':
      if (state.dialog.kind !== 'download') return state;
      return { ...state, dialog: { ...state.dialog, saveAs: action.value } };

    case 'OPEN_DELETE_TASK':
      return { ...state, dialog: { kind: 'delete-task', task: action.task } };

    case 'OPEN_DELETE_SELECTED':
      return { ...state, dialog: { kind: 'delete-selected' } };

    case 'OPEN_CLEAR_FINISHED':
      return { ...state, dialog: { kind: 'clear-finished' } };

    case 'OPEN_UPLOAD_CONFLICT':
      return { ...state, dialog: { kind: 'upload-conflict', conflict: action.conflict } };

    case 'CLOSE_DIALOG':
      if (action.expectedKind && state.dialog.kind !== action.expectedKind) {
        return state;
      }
      return { ...state, dialog: { kind: 'none' } };
  }
}
