import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatBackendLabel,
  formatEncodingLabel,
  formatTranscriptExport,
  isCursorOnFirstLine,
  isCursorOnLastLine,
  stepHistoryDown,
  stepHistoryUp,
} from './terminalHelpers.ts';

test('formatEncodingLabel and formatBackendLabel normalize known values', () => {
  assert.equal(formatEncodingLabel('utf-8'), 'UTF-8');
  assert.equal(formatEncodingLabel('gbk'), 'GBK');
  assert.equal(formatEncodingLabel('custom-enc'), 'CUSTOM-ENC');
  assert.equal(formatBackendLabel('processbuilder'), 'Java ProcessBuilder');
  assert.equal(formatBackendLabel('proc_open'), 'PHP proc_open');
  assert.equal(formatBackendLabel('custom_backend'), 'custom_backend');
});

test('history stepping preserves unsaved draft when returning from history', () => {
  const history = ['id', 'ps aux'];
  const up1 = stepHistoryUp(history, -1, 'grep -rn foo', '');
  assert.deepEqual(up1, { nextIdx: 1, nextInput: 'ps aux', nextDraft: 'grep -rn foo' });

  const up2 = stepHistoryUp(history, up1.nextIdx, up1.nextInput, up1.nextDraft);
  assert.deepEqual(up2, { nextIdx: 0, nextInput: 'id', nextDraft: 'grep -rn foo' });

  const down1 = stepHistoryDown(history, up2.nextIdx, up2.nextDraft);
  assert.deepEqual(down1, { nextIdx: 1, nextInput: 'ps aux' });

  const down2 = stepHistoryDown(history, down1.nextIdx, up2.nextDraft);
  assert.deepEqual(down2, { nextIdx: -1, nextInput: 'grep -rn foo' });
});

test('multiline cursor boundary helpers detect first and last line accurately', () => {
  const text = 'line1\nline2\nline3';
  assert.equal(isCursorOnFirstLine(text, 3), true);
  assert.equal(isCursorOnFirstLine(text, 6), false);
  assert.equal(isCursorOnLastLine(text, 14), true);
  assert.equal(isCursorOnLastLine(text, 8), false);
});

test('formatTranscriptExport includes exit metadata, cwd transition, stderr, and abort states', () => {
  const out = formatTranscriptExport([
    {
      cmd: 'cd /tmp',
      cwdBefore: '/var/www/app',
      cwdAfter: '/tmp',
      timestamp: '09:25:10',
      response: {
        exit_code: 0,
        stdout: '',
        stderr: '',
        cwd: '/tmp',
        backend: 'processbuilder',
        encoding: 'utf-8',
        duration_ms: 14,
        truncated: false,
        timed_out: false,
      },
    },
    {
      cmd: 'sleep 30',
      cwdBefore: '/tmp',
      timestamp: '09:26:00',
      aborted: true,
      error: 'Cancelled locally',
    },
    {
      cmd: 'cat /etc/shadow',
      cwdBefore: '/tmp',
      timestamp: '09:26:10',
      response: {
        exit_code: 1,
        stdout: '',
        stderr: 'Permission denied\n',
        cwd: '/tmp',
        backend: 'processbuilder',
        encoding: 'utf-8',
        duration_ms: 18,
        truncated: true,
        timed_out: false,
      },
    },
  ]);

  assert.match(
    out,
    /\/var\/www\/app -> \/tmp \$ cd \/tmp\s+# exit=0 \| duration=14ms \| backend=processbuilder \| encoding=UTF-8/
  );
  assert.match(out, /# status=aborted\nABORTED: Cancelled locally/);
  assert.match(
    out,
    /# exit=1 \| duration=18ms \| backend=processbuilder \| encoding=UTF-8 \| truncated=true/
  );
  assert.match(out, /\[stderr\]\nPermission denied/);
  assert.match(out, /\[truncated at safety cap\]/);
});
