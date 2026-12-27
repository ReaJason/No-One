import assert from 'node:assert/strict';
import test from 'node:test';

import { INITIAL_TRANSFER_UI_STATE, transferUiReducer } from './transferDialogReducer.ts';

test('transferUiReducer toggles settings panel independently of dialog state', () => {
  const s1 = transferUiReducer(INITIAL_TRANSFER_UI_STATE, { type: 'TOGGLE_SETTINGS' });
  assert.equal(s1.settingsExpanded, true);
  assert.equal(s1.dialog.kind, 'none');

  const s2 = transferUiReducer(s1, { type: 'OPEN_DELETE_SELECTED' });
  assert.equal(s2.settingsExpanded, true);
  assert.equal(s2.dialog.kind, 'delete-selected');
});

test('transferUiReducer enforces mutually exclusive dialogs and expectedKind close guard', () => {
  const s1 = transferUiReducer(INITIAL_TRANSFER_UI_STATE, {
    type: 'OPEN_UPLOAD',
    targetDir: '/tmp',
  });
  assert.equal(s1.dialog.kind, 'upload');
  assert.equal(s1.dialog.targetDir, '/tmp');
  assert.equal(s1.dialog.overwrite, false);

  const s2 = transferUiReducer(s1, { type: 'SET_UPLOAD_OVERWRITE', value: true });
  assert.equal(s2.dialog.kind, 'upload');
  if (s2.dialog.kind === 'upload') {
    assert.equal(s2.dialog.overwrite, true);
  }

  const s3 = transferUiReducer(s2, { type: 'OPEN_DOWNLOAD', remotePath: '/var/log/' });
  assert.equal(s3.dialog.kind, 'download');
  if (s3.dialog.kind === 'download') {
    assert.equal(s3.dialog.remotePath, '/var/log/');
    assert.equal(s3.dialog.destination, 'workspace');
  }

  // Closing with mismatched expectedKind is a no-op
  const s4 = transferUiReducer(s3, { type: 'CLOSE_DIALOG', expectedKind: 'upload' });
  assert.equal(s4.dialog.kind, 'download');

  // Closing with matching expectedKind closes dialog
  const s5 = transferUiReducer(s4, { type: 'CLOSE_DIALOG', expectedKind: 'download' });
  assert.equal(s5.dialog.kind, 'none');
});
