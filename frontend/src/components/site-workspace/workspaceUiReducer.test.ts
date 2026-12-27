import assert from 'node:assert/strict';
import test from 'node:test';

import { createInitialWorkspaceUiState, workspaceUiReducer } from './workspaceUiReducer.ts';

test('workspaceUiReducer handles dialog, inspector, and shortcut peek toggles', () => {
  let state = createInitialWorkspaceUiState();
  assert.equal(state.quickOpen, false);
  assert.equal(state.inspectorOpen, false);
  assert.equal(state.settingsOpen, false);
  assert.equal(state.shortcutPeekVisible, false);

  state = workspaceUiReducer(state, { type: 'TOGGLE_QUICK_OPEN' });
  assert.equal(state.quickOpen, true);
  state = workspaceUiReducer(state, { type: 'SET_QUICK_OPEN', open: false });
  assert.equal(state.quickOpen, false);

  state = workspaceUiReducer(state, { type: 'SET_INSPECTOR_OPEN', open: true });
  state = workspaceUiReducer(state, { type: 'SET_INSPECTOR_ERROR', error: 'timeout' });
  assert.equal(state.inspectorOpen, true);
  assert.equal(state.inspectorError, 'timeout');

  state = workspaceUiReducer(state, { type: 'SET_SHORTCUT_PEEK_VISIBLE', visible: true });
  state = workspaceUiReducer(state, { type: 'SET_SETTINGS_OPEN', open: true });
  assert.equal(state.shortcutPeekVisible, true);
  assert.equal(state.settingsOpen, true);
});

test('workspaceUiReducer handles pending tab switch, site deletion, and site change reset', () => {
  let state = createInitialWorkspaceUiState();
  state = workspaceUiReducer(state, {
    type: 'SET_PENDING_TAB_SWITCH',
    next: { kind: 'tab', tab: 'terminal' },
  });
  state = workspaceUiReducer(state, { type: 'SET_SITE_DELETED', deleted: true });
  state = workspaceUiReducer(state, { type: 'SET_INSPECTOR_ERROR', error: 'boom' });

  assert.deepEqual(state.pendingTabSwitch, { kind: 'tab', tab: 'terminal' });
  assert.equal(state.siteDeleted, true);
  assert.equal(state.inspectorError, 'boom');

  state = workspaceUiReducer(state, { type: 'RESET_FOR_SITE_CHANGE' });
  assert.equal(state.pendingTabSwitch, null);
  assert.equal(state.siteDeleted, false);
  assert.equal(state.inspectorError, '');
});
