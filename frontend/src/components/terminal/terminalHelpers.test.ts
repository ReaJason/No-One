import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatBackendLabel,
  formatEncodingLabel,
  formatPtyErrorMessage,
  formatTerminalPromptContext,
  formatTranscriptExport,
  getSupportedCmdExecBackends,
  hasCommandTemplatePlaceholder,
  isCursorOnFirstLine,
  isCursorOnLastLine,
  resolveCommandIdentity,
  resolveHistoryPromptUsername,
  resolvePtyOutputCharset,
  stepHistoryDown,
  stepHistoryUp,
  validateCommandTemplateInput,
  validateShellPathInput,
} from './terminalHelpers.ts';

test('formatEncodingLabel and formatBackendLabel normalize known values', () => {
  assert.equal(formatEncodingLabel('utf-8'), 'UTF-8');
  assert.equal(formatEncodingLabel('gbk'), 'GBK');
  assert.equal(formatEncodingLabel('custom-enc'), 'CUSTOM-ENC');
  assert.equal(formatBackendLabel('processbuilder'), 'Java ProcessBuilder');
  assert.equal(formatBackendLabel('process_builder'), 'Java ProcessBuilder');
  assert.equal(formatBackendLabel('fork_and_exec'), 'Java fork_and_exec');
  assert.equal(formatBackendLabel('jna'), 'Java JNA');
  assert.equal(formatBackendLabel('ffm'), 'Java FFM');
  assert.equal(formatBackendLabel('native_helper'), 'Native Helper');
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

test('formatTerminalPromptContext joins the remote user and working directory', () => {
  assert.equal(
    formatTerminalPromptContext('IIS APPPOOL\\DefaultAppPool', 'C:\\Windows\\System32\\inetsrv'),
    'IIS APPPOOL\\DefaultAppPool@C:\\Windows\\System32\\inetsrv'
  );
  assert.equal(formatTerminalPromptContext('www-data', '/var/www/html'), 'www-data@/var/www/html');
  assert.equal(formatTerminalPromptContext('', '/var/www/html'), '/var/www/html');
  assert.equal(formatTerminalPromptContext('www-data', ''), 'www-data@~');
  assert.equal(formatTerminalPromptContext(' ', ' '), '~');
});

test('command template validation accepts empty and placeholder templates only', () => {
  assert.equal(validateCommandTemplateInput(''), 'ok');
  assert.equal(validateCommandTemplateInput('   '), 'ok');
  assert.equal(validateCommandTemplateInput('{{command}} 2>&1'), 'ok');
  assert.equal(validateCommandTemplateInput('{{cmd}} | tee /tmp/out'), 'ok');
  assert.equal(validateCommandTemplateInput('echo without placeholder'), 'missing_placeholder');
  assert.equal(hasCommandTemplatePlaceholder('{{command}}'), true);
  assert.equal(hasCommandTemplatePlaceholder('{{cmd}}'), true);
  assert.equal(hasCommandTemplatePlaceholder('plain'), false);
});

test('shell path validation requires an absolute POSIX executable path', () => {
  assert.equal(validateShellPathInput(''), 'ok');
  assert.equal(validateShellPathInput('/bin/sh'), 'ok');
  assert.equal(validateShellPathInput(' /bin/bash '), 'ok');
  assert.equal(validateShellPathInput('bin/bash'), 'not_absolute');
  assert.equal(validateShellPathInput('/'), 'not_absolute');
  assert.equal(validateShellPathInput('/bin/bash\nid'), 'control_character');
});

test('resolveCommandIdentity restores elevated identity only while the capability is active', () => {
  assert.equal(
    resolveCommandIdentity(true, { status: 'elevated' }, { command_identity: 'elevated' }),
    'elevated'
  );
  assert.equal(
    resolveCommandIdentity(true, { status: 'elevated' }, { command_identity: 'original' }),
    'original'
  );
  assert.equal(
    resolveCommandIdentity(true, { status: 'expired' }, { command_identity: 'elevated' }),
    'original'
  );
  assert.equal(
    resolveCommandIdentity(false, { status: 'elevated' }, { command_identity: 'elevated' }),
    'original'
  );
});

test('resolveHistoryPromptUsername prefers persisted identity labels and elevated identities', () => {
  assert.equal(resolveHistoryPromptUsername(undefined, 'www-data', ''), 'www-data');
  assert.equal(
    resolveHistoryPromptUsername(
      {
        identity_label: 'IIS APPPOOL\\DefaultAppPool',
        elevated: false,
        executor_kind: 'native',
      },
      'fallback-user',
      ''
    ),
    'IIS APPPOOL\\DefaultAppPool'
  );
  assert.equal(
    resolveHistoryPromptUsername(
      {
        identity_label: 'NT AUTHORITY\\SYSTEM',
        elevated: true,
        executor_kind: 'windows_token',
      },
      'www-data',
      'root'
    ),
    'NT AUTHORITY\\SYSTEM'
  );
  assert.equal(
    resolveHistoryPromptUsername(
      {
        elevated: true,
        executor_kind: 'existing_root',
      },
      'www-data',
      'root'
    ),
    'root'
  );
  assert.equal(
    resolveHistoryPromptUsername(
      {
        elevated: true,
        executor_kind: 'windows_token',
      },
      'www-data',
      ''
    ),
    'NT AUTHORITY\\SYSTEM'
  );
  assert.equal(
    resolveHistoryPromptUsername(
      {
        elevated: true,
        executor_kind: 'existing_root',
      },
      'www-data',
      ''
    ),
    'www-data'
  );
  assert.equal(
    resolveHistoryPromptUsername(
      {
        elevated: true,
        executor_kind: 'existing_root',
      },
      ' ',
      ''
    ),
    ''
  );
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

test('getSupportedCmdExecBackends filters Java-only execution backends off non-Java runtimes', () => {
  const javaBackends = getSupportedCmdExecBackends('java');
  assert.equal(javaBackends.includes('process_builder'), true);
  assert.equal(javaBackends.includes('fork_and_exec'), true);
  assert.equal(javaBackends.includes('jna'), true);
  assert.equal(javaBackends.includes('ffm'), true);

  const nodeBackends = getSupportedCmdExecBackends('nodejs');
  assert.deepEqual(nodeBackends, ['auto']);

  const phpBackends = getSupportedCmdExecBackends('php');
  assert.deepEqual(phpBackends, ['auto']);

  const dotnetBackends = getSupportedCmdExecBackends('dotnet');
  assert.deepEqual(dotnetBackends, ['auto', 'native_helper']);
});

test('formatPtyErrorMessage deduplicates repeated error_code prefix', () => {
  assert.equal(
    formatPtyErrorMessage(
      'pty_not_supported',
      'pty_not_supported: interactive stream unavailable',
      'fallback'
    ),
    'pty_not_supported: interactive stream unavailable'
  );
  assert.equal(
    formatPtyErrorMessage('pty_not_supported', 'interactive stream unavailable', 'fallback'),
    'pty_not_supported: interactive stream unavailable'
  );
  assert.equal(formatPtyErrorMessage(undefined, '', 'fallback'), 'fallback');
});

test('resolvePtyOutputCharset uses gb18030 for Windows GBK pipe-fallback sessions', () => {
  assert.equal(resolvePtyOutputCharset('pipe', 'auto', 'GBK'), 'gb18030');
  assert.equal(resolvePtyOutputCharset('pipe', 'auto', 'gb2312'), 'gb18030');
  assert.equal(resolvePtyOutputCharset('pipe', 'utf-8', 'GBK'), 'utf-8');
  assert.equal(resolvePtyOutputCharset('pty', 'auto', 'GBK'), 'utf-8');
});
