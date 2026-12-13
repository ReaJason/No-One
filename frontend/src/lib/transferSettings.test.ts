import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_TRANSFER_SETTINGS,
  chunkSizeBytesFromKiB,
  clampChunkSizeKiB,
  effectiveChecksumAlgorithm,
  estimateEtaSeconds,
  formatChunkSize,
  formatEta,
  formatTransferSpeed,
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

test('normalizes partial or malformed stored settings safely', () => {
  assert.deepEqual(normalizeTransferSettings(null), DEFAULT_TRANSFER_SETTINGS);
  assert.deepEqual(
    normalizeTransferSettings({
      chunkSizeKiB: 9999,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
    }),
    {
      chunkSizeKiB: 1024,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
      createParents: true,
      autoSaveBrowserDownloads: true,
    }
  );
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
});
