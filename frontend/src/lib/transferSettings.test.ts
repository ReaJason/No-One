import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_TRANSFER_SETTINGS,
  chunkSizeBytesFromKiB,
  clampChunkMaxRetries,
  clampChunkSizeKiB,
  effectiveChecksumAlgorithm,
  estimateEtaSeconds,
  formatChunkSize,
  formatEta,
  formatTransferDuration,
  formatTransferSpeed,
  isDefaultTransferSettings,
  normalizeTransferSettings,
} from './transferSettings.ts';

test('clamps chunk size KiB to valid plugin range [1, 1024]', () => {
  assert.equal(clampChunkSizeKiB(0), 1);
  assert.equal(clampChunkSizeKiB(-50), 1);
  assert.equal(clampChunkSizeKiB(64), 64);
  assert.equal(clampChunkSizeKiB(4096), 1024);
  assert.equal(clampChunkSizeKiB(Number.NaN), 256);
  assert.equal(chunkSizeBytesFromKiB(64), 65536);
});

test('resolves effective checksum algorithm according to verifyChecksum toggle', () => {
  assert.equal(
    effectiveChecksumAlgorithm({
      ...DEFAULT_TRANSFER_SETTINGS,
      verifyChecksum: true,
      checksumAlgorithm: 'md5',
    }),
    'md5'
  );
  assert.equal(
    effectiveChecksumAlgorithm({
      ...DEFAULT_TRANSFER_SETTINGS,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
    }),
    'none'
  );
  assert.equal(
    effectiveChecksumAlgorithm({
      ...DEFAULT_TRANSFER_SETTINGS,
      verifyChecksum: true,
      checksumAlgorithm: 'sha256',
    }),
    'sha256'
  );
});

test('clamps chunk max retries to valid range [0, 10]', () => {
  assert.equal(clampChunkMaxRetries(-3), 0);
  assert.equal(clampChunkMaxRetries(0), 0);
  assert.equal(clampChunkMaxRetries(5), 5);
  assert.equal(clampChunkMaxRetries(99), 10);
  assert.equal(clampChunkMaxRetries(Number.NaN), 3);
});

test('normalizes partial or malformed stored settings safely', () => {
  assert.deepEqual(normalizeTransferSettings(null), DEFAULT_TRANSFER_SETTINGS);
  assert.deepEqual(
    normalizeTransferSettings({
      chunkSizeKiB: 9999,
      chunkMaxRetries: 42,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
    }),
    {
      chunkSizeKiB: 1024,
      chunkMaxRetries: 10,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
      createParents: true,
      autoSaveBrowserDownloads: true,
    }
  );
  assert.equal(normalizeTransferSettings({ chunkMaxRetries: 0 }).chunkMaxRetries, 0);
});

test('formats chunk sizes, speeds, and ETA cleanly', () => {
  assert.equal(formatChunkSize(1024 * 1024), '1 MiB');
  assert.equal(formatChunkSize(256 * 1024), '256 KiB');
  assert.equal(formatChunkSize(1536), '1.5 KiB');
  assert.equal(formatTransferSpeed(0), '—');
  assert.equal(formatTransferSpeed(256 * 1024), '256.0 KiB/s');
  assert.equal(formatTransferSpeed(2 * 1024 * 1024), '2.0 MiB/s');
  assert.equal(estimateEtaSeconds(1024, 5120, 1024), 4);
  assert.equal(estimateEtaSeconds(5120, 5120, 1024), null);
  assert.equal(formatEta(45), '45s');
  assert.equal(formatEta(125), '2m 5s');
  assert.equal(formatTransferDuration('2026-12-18T03:25:01Z', '2026-12-18T03:26:12Z'), '1m 11s');
  assert.equal(
    formatTransferDuration('2026-12-18T03:25:01.000Z', '2026-12-18T03:25:01.400Z'),
    '<1s'
  );
  assert.equal(formatTransferDuration('2026-12-18T03:26:12Z', '2026-12-18T03:25:01Z'), null);
  assert.equal(formatTransferDuration(undefined, '2026-12-18T03:26:12Z'), null);
  assert.equal(isDefaultTransferSettings(DEFAULT_TRANSFER_SETTINGS), true);
  assert.equal(
    isDefaultTransferSettings({ ...DEFAULT_TRANSFER_SETTINGS, chunkSizeKiB: 512 }),
    false
  );
});
