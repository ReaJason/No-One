import assert from 'node:assert/strict';
import test from 'node:test';

import {
  HTTP_DOWNLOAD_ERROR_LABEL_KEYS,
  httpDownloadErrorLabelKey,
  httpDownloadEtaSeconds,
  httpDownloadProgressPercent,
  canRestartHTTPDownload,
  canResumeHTTPDownload,
  isHTTPDownloadActive,
  isHTTPDownloadTerminal,
} from './httpDownloadUi.ts';

test('reports progress only when total length is known, except completed tasks', () => {
  assert.equal(
    httpDownloadProgressPercent({
      status: 'running',
      bytes_downloaded: 1024,
      total_bytes: 4096,
      total_bytes_known: false,
    }),
    null
  );
  assert.equal(
    httpDownloadProgressPercent({
      status: 'running',
      bytes_downloaded: 1024,
      total_bytes: 4096,
      total_bytes_known: true,
    }),
    25
  );
  assert.equal(
    httpDownloadProgressPercent({
      status: 'completed',
      bytes_downloaded: 0,
      total_bytes: 0,
      total_bytes_known: false,
    }),
    100
  );
  assert.equal(
    httpDownloadProgressPercent({
      status: 'running',
      bytes_downloaded: 5120,
      total_bytes: 4096,
      total_bytes_known: true,
    }),
    100
  );
});

test('calculates ETA for active downloads and omits it without usable totals or speed', () => {
  assert.equal(
    httpDownloadEtaSeconds({
      status: 'running',
      bytes_downloaded: 1024,
      total_bytes: 5120,
      total_bytes_known: true,
      speed_bytes_per_sec: 1024,
    }),
    4
  );
  assert.equal(
    httpDownloadEtaSeconds({
      status: 'running',
      bytes_downloaded: 1024,
      total_bytes: 5120,
      total_bytes_known: false,
      speed_bytes_per_sec: 1024,
    }),
    null
  );
  assert.equal(
    httpDownloadEtaSeconds({
      status: 'completed',
      bytes_downloaded: 1024,
      total_bytes: 5120,
      total_bytes_known: true,
      speed_bytes_per_sec: 1024,
    }),
    null
  );
  assert.equal(
    httpDownloadEtaSeconds({
      status: 'running',
      bytes_downloaded: 1024,
      total_bytes: 5120,
      total_bytes_known: true,
      speed_bytes_per_sec: 0,
    }),
    null
  );
});

test('limits resume actions when checksum or range validation requires restart', () => {
  assert.equal(canResumeHTTPDownload({ status: 'failed', error_code: 'network_error' }), true);
  assert.equal(canResumeHTTPDownload({ status: 'canceled', error_code: 'canceled' }), true);
  assert.equal(canResumeHTTPDownload({ status: 'failed', error_code: 'checksum_mismatch' }), false);
  assert.equal(
    canResumeHTTPDownload({ status: 'failed', error_code: 'resume_invalidated' }),
    false
  );
  assert.equal(canResumeHTTPDownload({ status: 'running', error_code: 'network_error' }), false);
  assert.equal(canResumeHTTPDownload({ status: 'completed', error_code: '' }), false);

  assert.equal(canRestartHTTPDownload({ status: 'failed' }), true);
  assert.equal(canRestartHTTPDownload({ status: 'canceled' }), true);
  assert.equal(canRestartHTTPDownload({ status: 'running' }), false);
  assert.equal(canRestartHTTPDownload({ status: 'completed' }), false);
});

test('classifies active and terminal download states and maps error codes', () => {
  for (const status of ['queued', 'running', 'canceling']) {
    assert.equal(isHTTPDownloadActive(status), true);
    assert.equal(isHTTPDownloadTerminal(status), false);
  }
  for (const status of ['completed', 'failed', 'canceled']) {
    assert.equal(isHTTPDownloadActive(status), false);
    assert.equal(isHTTPDownloadTerminal(status), true);
  }
  assert.equal(httpDownloadErrorLabelKey(), null);
  assert.equal(httpDownloadErrorLabelKey('unknown_error'), null);
  assert.equal(
    httpDownloadErrorLabelKey('resume_invalidated'),
    HTTP_DOWNLOAD_ERROR_LABEL_KEYS.resume_invalidated
  );
});
