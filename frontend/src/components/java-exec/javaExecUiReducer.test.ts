import assert from 'node:assert/strict';
import test from 'node:test';

import { INITIAL_JAVA_EXEC_UI_STATE, javaExecUiReducer } from './javaExecUiReducer.ts';

test('javaExecUiReducer updates panel busy flags and UI toggles cleanly', () => {
  const s1 = javaExecUiReducer(INITIAL_JAVA_EXEC_UI_STATE, {
    type: 'SET_PANEL_BUSY',
    panel: 'jar',
    busy: true,
  });
  assert.equal(s1.panelBusy.jar, true);
  assert.equal(s1.panelBusy.jna, false);

  const s2 = javaExecUiReducer(s1, { type: 'SET_HISTORY_OPEN', open: true });
  assert.equal(s2.historyOpen, true);
  assert.equal(s2.autoStub, true);

  const s3 = javaExecUiReducer(s2, { type: 'SET_AUTO_STUB', value: false });
  assert.equal(s3.autoStub, false);
});

test('javaExecUiReducer manages save-script dialog lifecycle and resets error on name edit', () => {
  const s1 = javaExecUiReducer(INITIAL_JAVA_EXEC_UI_STATE, {
    type: 'OPEN_SAVE_SCRIPT',
    name: 'Test',
    desc: 'Desc',
    method: 'run',
    params: [],
  });
  assert.equal(s1.saveScriptDialog.open, true);

  const s2 = javaExecUiReducer(s1, { type: 'SET_SCRIPT_ERROR', error: 'required' });
  assert.equal(s2.saveScriptDialog.open && s2.saveScriptDialog.error, 'required');

  const s3 = javaExecUiReducer(s2, { type: 'SET_SCRIPT_NAME', value: 'Updated' });
  assert.equal(s3.saveScriptDialog.open && s3.saveScriptDialog.name, 'Updated');
  assert.equal(s3.saveScriptDialog.open && s3.saveScriptDialog.error, '');

  const s4 = javaExecUiReducer(s3, { type: 'CLOSE_SAVE_SCRIPT' });
  assert.equal(s4.saveScriptDialog.open, false);
});
