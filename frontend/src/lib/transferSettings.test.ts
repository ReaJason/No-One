import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_TRANSFER_SETTINGS,
  buildTransferWireOptions,
  chunkSizeBytesFromKiB,
  clampChunkMaxRetries,
  clampChunkSizeKiB,
  effectiveChecksumAlgorithm,
  estimateChunkCountRange,
  estimateEtaSeconds,
  formatChunkRange,
  formatChunkSize,
  formatEta,
  formatTransferDuration,
  formatTransferSpeed,
  isDefaultTransferSettings,
  isEffectiveForceUnary,
  normalizeTransferSettings,
  resolveEffectiveSiteTransferSettings,
  toSiteTransferPreferences,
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
      minChunkSizeKiB: 256,
      maxChunkSizeKiB: 64,
      minDelayMs: 500,
      maxDelayMs: 100,
    }),
    {
      ...DEFAULT_TRANSFER_SETTINGS,
      chunkSizeKiB: 1024,
      chunkMaxRetries: 10,
      verifyChecksum: false,
      checksumAlgorithm: 'md5',
      minChunkSizeKiB: 256,
      maxChunkSizeKiB: 256,
      minDelayMs: 500,
      maxDelayMs: 500,
    }
  );
  assert.equal(normalizeTransferSettings({ chunkMaxRetries: 0 }).chunkMaxRetries, 0);
});

test('resolves force-unary auto-enforcement, site overrides, wire options, and chunk estimates', () => {
  assert.equal(isEffectiveForceUnary(DEFAULT_TRANSFER_SETTINGS), false);
  assert.equal(
    isEffectiveForceUnary({ ...DEFAULT_TRANSFER_SETTINGS, randomChunkSize: true }),
    true
  );
  assert.equal(isEffectiveForceUnary({ ...DEFAULT_TRANSFER_SETTINGS, delayEnabled: true }), true);
  assert.equal(isEffectiveForceUnary({ ...DEFAULT_TRANSFER_SETTINGS, verifyPerChunk: true }), true);
  assert.equal(
    isEffectiveForceUnary({ ...DEFAULT_TRANSFER_SETTINGS, remoteStagingMode: 'target_dir' }),
    true
  );

  const sitePrefs = toSiteTransferPreferences(
    {
      ...DEFAULT_TRANSFER_SETTINGS,
      randomChunkSize: true,
      minChunkSizeKiB: 16,
      maxChunkSizeKiB: 48,
      delayEnabled: true,
      minDelayMs: 20,
      maxDelayMs: 80,
      maxConcurrentTransfers: 4,
      conflictPolicy: 'rename',
      remoteStagingMode: 'target_dir',
      preserveMtime: true,
    },
    true
  );
  const resolved = resolveEffectiveSiteTransferSettings(DEFAULT_TRANSFER_SETTINGS, sitePrefs);
  assert.equal(resolved.randomChunkSize, true);
  assert.equal(resolved.minChunkSizeKiB, 16);
  assert.equal(resolved.maxChunkSizeKiB, 48);
  assert.equal(resolved.maxConcurrentTransfers, 4);
  assert.equal(resolved.conflictPolicy, 'rename');
  assert.equal(resolved.remoteStagingMode, 'target_dir');
  assert.equal(resolved.preserveMtime, true);

  const disabledResolved = resolveEffectiveSiteTransferSettings(DEFAULT_TRANSFER_SETTINGS, {
    ...sitePrefs,
    enabled: false,
  });
  assert.equal(disabledResolved.randomChunkSize, false);

  const wire = buildTransferWireOptions(resolved, {
    includeUploadOnly: true,
    sourceMtimeSec: 1712345678.9,
  });
  assert.equal(wire.random_chunk_size, true);
  assert.equal(wire.min_chunk_size, 16 * 1024);
  assert.equal(wire.max_chunk_size, 48 * 1024);
  assert.equal(wire.remote_staging_mode, 'target_dir');
  assert.equal(wire.source_mtime, 1712345678);

  const est = estimateChunkCountRange(96 * 1024, resolved);
  assert.deepEqual(est, { minChunks: 2, maxChunks: 6 });

  const cappedEst = estimateChunkCountRange(96 * 1024, resolved, 32 * 1024);
  assert.deepEqual(cappedEst, { minChunks: 3, maxChunks: 6 });
});

test('formats chunk sizes, speeds, and ETA cleanly', () => {
  assert.equal(formatChunkSize(1024 * 1024), '1 MiB');
  assert.equal(formatChunkSize(256 * 1024), '256 KiB');
  assert.equal(formatChunkSize(1536), '1.5 KiB');
  assert.equal(formatChunkRange(16 * 1024, 64 * 1024), '16 KiB~64 KiB');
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
