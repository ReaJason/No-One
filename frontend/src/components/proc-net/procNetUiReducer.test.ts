import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import { createInitialProcNetUiState, procNetUiReducer } from './procNetUiReducer.ts';

describe('procNetUiReducer', () => {
  it('handles selection, jump history stack, jump back, and clear link', () => {
    let state = createInitialProcNetUiState();

    state = procNetUiReducer(state, {
      type: 'SELECT_ACTIVE_PID',
      pid: 100,
      pane: 'port',
      focusProcRow: true,
    });
    assert.equal(state.selectedPid, 100);
    assert.equal(state.focusedProcRowKey, 'a:100');
    assert.equal(state.scrollTarget?.pane, 'port');
    assert.equal(state.scrollTarget?.pid, 100);
    assert.equal(state.scrollTarget?.seq, 1);

    state = procNetUiReducer(state, {
      type: 'JUMP_TO_PID',
      pid: 200,
      prevEntry: { pid: 100, name: 'nginx' },
    });
    assert.equal(state.selectedPid, 200);
    assert.deepEqual(state.pidHistoryStack, [{ pid: 100, name: 'nginx' }]);
    assert.equal(state.scrollTarget?.pane, 'both');
    assert.equal(state.scrollTarget?.seq, 2);

    state = procNetUiReducer(state, { type: 'JUMP_BACK' });
    assert.equal(state.selectedPid, 100);
    assert.deepEqual(state.pidHistoryStack, []);
    assert.equal(state.scrollTarget?.pid, 100);

    state = procNetUiReducer(state, { type: 'SET_FILTER_PROC_BY_LINKED', enabled: true });
    state = procNetUiReducer(state, { type: 'SET_FILTER_PORT_BY_LINKED', enabled: true });
    state = procNetUiReducer(state, { type: 'CLEAR_LINK' });
    assert.equal(state.selectedPid, null);
    assert.equal(state.filterProcByLinked, false);
    assert.equal(state.filterPortByLinked, false);
  });

  it('handles snapshot reset, warnings, and exited process toggle', () => {
    let state = createInitialProcNetUiState();
    state = procNetUiReducer(state, { type: 'TOGGLE_WARNINGS_EXPANDED' });
    state = procNetUiReducer(state, { type: 'SET_WARNINGS_DISMISSED', dismissed: true });
    assert.equal(state.warningsExpanded, true);
    assert.equal(state.warningsDismissed, true);

    state = procNetUiReducer(state, {
      type: 'APPLY_SNAPSHOT_RESET',
      nextSelectedPid: 42,
      resetLinkedFilters: true,
    });
    assert.equal(state.selectedPid, 42);
    assert.equal(state.warningsExpanded, false);
    assert.equal(state.warningsDismissed, false);

    const exited = { pid: 999, ppid: 1, name: 'old', user: 'root', command: 'old', port_count: 0 };
    state = procNetUiReducer(state, { type: 'TOGGLE_EXITED_PROC', proc: exited });
    assert.equal(state.selectedPid, null);
    assert.equal(state.selectedExitedProc?.pid, 999);
    state = procNetUiReducer(state, { type: 'TOGGLE_EXITED_PROC', proc: exited });
    assert.equal(state.selectedExitedProc, null);
  });
});
