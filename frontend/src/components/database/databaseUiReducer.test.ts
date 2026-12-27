import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import {
  createInitialDatabaseUiState,
  databaseUiReducer,
  normalizeQuerySplitRatio,
} from './databaseUiReducer.ts';

describe('databaseUiReducer', () => {
  it('initializes from preferences with normalized split ratio', () => {
    const state = createInitialDatabaseUiState({
      sidebar_open: false,
      sidebar_width: 300,
      inspector_open: true,
      inspector_width: 400,
      query_split_ratio: 60,
    });
    assert.equal(state.sidebarOpen, false);
    assert.equal(state.sidebarWidth, 300);
    assert.equal(state.inspectorOpen, true);
    assert.equal(state.inspectorWidth, 400);
    assert.equal(state.querySplitRatio, 0.6);
    assert.equal(normalizeQuerySplitRatio(undefined), 0.42);
    assert.equal(normalizeQuerySplitRatio(0.95), 0.8);
    assert.equal(normalizeQuerySplitRatio(5), 0.2);
  });

  it('opens and closes connection dialog while clearing draft on close', () => {
    let state = createInitialDatabaseUiState();
    state = databaseUiReducer(state, {
      type: 'OPEN_CONN_DIALOG',
      initialDraft: { name: 'sqlite-app', engine: 'sqlite', path: '/tmp/app.db' },
    });
    assert.equal(state.connDialogOpen, true);
    assert.equal(state.connInitialDraft?.name, 'sqlite-app');

    state = databaseUiReducer(state, { type: 'SET_CONN_DIALOG_OPEN', open: false });
    assert.equal(state.connDialogOpen, false);
    assert.equal(state.connInitialDraft, null);
  });

  it('opens diagnostics inspector and manages export popover context', () => {
    let state = createInitialDatabaseUiState();
    state = databaseUiReducer(state, { type: 'OPEN_DIAGNOSTICS' });
    assert.equal(state.inspectorOpen, true);
    assert.equal(state.inspectorTab, 'diagnostics');

    state = databaseUiReducer(state, {
      type: 'REQUEST_EXPORT',
      context: { connectionId: 'c1', table: 'users', sourceSql: 'SELECT * FROM users' },
    });
    assert.equal(state.exportPopoverOpen, true);
    assert.equal(state.exportContext?.table, 'users');

    state = databaseUiReducer(state, { type: 'SET_EXPORT_POPOVER_OPEN', open: false });
    assert.equal(state.exportPopoverOpen, false);
    assert.equal(state.exportContext, null);
  });

  it('toggles sidebar, inspector, and quick jump panels', () => {
    let state = createInitialDatabaseUiState();
    state = databaseUiReducer(state, { type: 'TOGGLE_SIDEBAR' });
    assert.equal(state.sidebarOpen, false);
    state = databaseUiReducer(state, { type: 'TOGGLE_INSPECTOR' });
    assert.equal(state.inspectorOpen, true);
    state = databaseUiReducer(state, { type: 'TOGGLE_QUICK_JUMP' });
    assert.equal(state.quickJumpOpen, true);
  });
});
