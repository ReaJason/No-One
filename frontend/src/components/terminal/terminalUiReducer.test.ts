import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import { createInitialTerminalUiState, terminalUiReducer } from './terminalUiReducer.ts';

describe('terminalUiReducer', () => {
  it('manages CWD inline editing draft lifecycle', () => {
    let state = createInitialTerminalUiState(true);
    assert.equal(state.wrapLines, true);
    assert.equal(state.editingCwd, false);

    state = terminalUiReducer(state, { type: 'START_EDIT_CWD', draft: '/var/www' });
    assert.equal(state.editingCwd, true);
    assert.equal(state.cwdDraft, '/var/www');

    state = terminalUiReducer(state, { type: 'SET_CWD_DRAFT', draft: '/tmp' });
    assert.equal(state.cwdDraft, '/tmp');

    state = terminalUiReducer(state, { type: 'STOP_EDIT_CWD' });
    assert.equal(state.editingCwd, false);
  });

  it('clears blockedCommand when OPSEC is disabled', () => {
    let state = createInitialTerminalUiState(false);
    state = terminalUiReducer(state, {
      type: 'SET_BLOCKED_COMMAND',
      blocked: { cmd: 'whoami', identity: 'original' },
    });
    assert.equal(state.blockedCommand?.cmd, 'whoami');

    state = terminalUiReducer(state, { type: 'SET_OPSEC_ENABLED', enabled: false });
    assert.equal(state.opsecEnabled, false);
    assert.equal(state.blockedCommand, null);
  });

  it('resets transient UI state when switching sites', () => {
    let state = createInitialTerminalUiState(false);
    state = terminalUiReducer(state, { type: 'SET_TERMINAL_MODE', mode: 'pty' });
    state = terminalUiReducer(state, { type: 'START_EDIT_CWD', draft: '/etc' });
    state = terminalUiReducer(state, {
      type: 'SET_BLOCKED_COMMAND',
      blocked: { cmd: 'id', identity: 'elevated' },
    });

    state = terminalUiReducer(state, { type: 'RESET_FOR_SITE', wrapLines: true });
    assert.equal(state.terminalMode, 'command');
    assert.equal(state.editingCwd, false);
    assert.equal(state.wrapLines, true);
    assert.equal(state.blockedCommand, null);
  });
});
