import assert from 'node:assert/strict';
import test from 'node:test';

import {
  applyServerUpdateStatus,
  getAppUpdateState,
  isUpdatePhaseBusy,
  resetAppUpdateStoreForTest,
  restartAppUpdate,
} from './appUpdateStore.ts';

test('applyServerUpdateStatus maps server progress, changelog notes, and target capabilities', () => {
  resetAppUpdateStoreForTest();
  applyServerUpdateStatus({
    current_version: '2026.12.0',
    prerelease: false,
    released: true,
    channel: 'stable',
    auto_check: true,
    public_key_configured: true,
    target: {
      os: 'darwin',
      arch: 'arm64',
      surface: 'macos-app',
      bundled_jre: true,
      can_self_update: true,
    },
    last_check: {
      checked_at: '2026-12-23T12:00:00Z',
      channel: 'stable',
      current_version: '2026.12.0',
      latest_version: '2027.1.0',
      latest_tag: 'v2027.1.0',
      prerelease: false,
      update_available: true,
      release_url: 'https://github.com/ReaJason/No-One/releases/tag/v2027.1.0',
      notes: '### Features\n- Added update popover.',
      signature_checked: true,
      signed: true,
    },
    progress: {
      phase: 'available',
      version: '2027.1.0',
      notes: '### Features\n- Added update popover.',
      manual: true,
    },
  });

  const st = getAppUpdateState();
  assert.equal(st.phase, 'available');
  assert.equal(st.version, '2027.1.0');
  assert.equal(st.hasAvailableUpdate, true);
  assert.equal(st.signed, true);
  assert.equal(st.checkedAt, '2026-12-23T12:00:00Z');
  assert.equal(st.canSelfUpdate, true);
  assert.equal(st.releaseUrl, 'https://github.com/ReaJason/No-One/releases/tag/v2027.1.0');
  assert.equal(st.notes, '### Features\n- Added update popover.');
});

test('applyServerUpdateStatus derives download percent from byte counts and busy phases', () => {
  resetAppUpdateStoreForTest();
  applyServerUpdateStatus({
    current_version: '2026.12.0',
    prerelease: false,
    released: true,
    channel: 'stable',
    auto_check: true,
    public_key_configured: true,
    target: {
      os: 'darwin',
      arch: 'arm64',
      surface: 'macos-app',
      bundled_jre: true,
      can_self_update: true,
    },
    progress: {
      phase: 'downloading',
      version: '2027.1.0',
      downloaded_bytes: 50,
      total_bytes: 200,
      manual: true,
    },
  });

  const st = getAppUpdateState();
  assert.equal(st.phase, 'downloading');
  assert.equal(st.percent, 25);
  assert.equal(st.downloadedBytes, 50);
  assert.equal(st.totalBytes, 200);
  assert.equal(isUpdatePhaseBusy(st.phase), true);

  applyServerUpdateStatus({
    current_version: '2026.12.0',
    prerelease: false,
    released: true,
    channel: 'stable',
    auto_check: true,
    public_key_configured: true,
    target: {
      os: 'darwin',
      arch: 'arm64',
      surface: 'macos-app',
      bundled_jre: true,
      can_self_update: true,
    },
    last_check: {
      checked_at: '2026-12-23T12:00:00Z',
      channel: 'stable',
      current_version: '2026.12.0',
      latest_version: '2027.1.0',
      latest_tag: 'v2027.1.0',
      prerelease: false,
      update_available: true,
      release_url: 'https://github.com/ReaJason/No-One/releases/tag/v2027.1.0',
      notes: '### Features\n- Retryable error.',
      signature_checked: true,
      signed: true,
    },
    progress: {
      phase: 'error',
      version: '2027.1.0',
      error: 'network reset',
      manual: true,
    },
  });
  const errSt = getAppUpdateState();
  assert.equal(errSt.phase, 'error');
  assert.equal(errSt.hasAvailableUpdate, true);
  assert.equal(errSt.version, '2027.1.0');
  assert.equal(errSt.error, 'network reset');
  resetAppUpdateStoreForTest();
});

test('restartAppUpdate returns ok=false when not ready and aborts when beforeRestart throws', async () => {
  resetAppUpdateStoreForTest();
  const idleRes = await restartAppUpdate();
  assert.equal(idleRes.ok, false);

  applyServerUpdateStatus({
    current_version: '2026.12.0',
    prerelease: false,
    released: true,
    channel: 'stable',
    auto_check: true,
    public_key_configured: true,
    target: {
      os: 'darwin',
      arch: 'arm64',
      surface: 'macos-app',
      bundled_jre: true,
      can_self_update: true,
    },
    progress: {
      phase: 'ready',
      version: '2027.1.0',
      percent: 100,
    },
  });

  await assert.rejects(
    () =>
      restartAppUpdate(async () => {
        throw new Error('unsaved work');
      }),
    /unsaved work/
  );
  assert.equal(getAppUpdateState().phase, 'ready');
});

test('applyServerUpdateStatus omits non-HTTP(S) release_url values and preserves valid HTTP(S) URLs', () => {
  for (const unsafeUrl of [
    'file:///tmp/inert-release-marker',
    'javascript:alert(1)',
    'custom-scheme://open',
    'data:text/html,<script>alert(1)</script>',
  ]) {
    resetAppUpdateStoreForTest();
    applyServerUpdateStatus({
      current_version: '2026.12.0',
      prerelease: false,
      released: true,
      channel: 'stable',
      auto_check: true,
      public_key_configured: true,
      target: {
        os: 'linux',
        arch: 'amd64',
        surface: 'standalone',
        bundled_jre: true,
        can_self_update: true,
      },
      last_check: {
        checked_at: '2026-12-23T12:00:00Z',
        channel: 'stable',
        current_version: '2026.12.0',
        latest_version: '2027.1.0',
        latest_tag: 'v2027.1.0',
        prerelease: false,
        update_available: true,
        release_url: unsafeUrl,
        signature_checked: true,
        signed: true,
      },
      progress: {
        phase: 'available',
        version: '2027.1.0',
      },
    });
    assert.equal(getAppUpdateState().releaseUrl, '', `expected ${unsafeUrl} to be stripped`);
  }

  resetAppUpdateStoreForTest();
  applyServerUpdateStatus({
    current_version: '2026.12.0',
    prerelease: false,
    released: true,
    channel: 'stable',
    auto_check: true,
    public_key_configured: true,
    target: {
      os: 'linux',
      arch: 'amd64',
      surface: 'standalone',
      bundled_jre: true,
      can_self_update: true,
    },
    last_check: {
      checked_at: '2026-12-23T12:00:00Z',
      channel: 'stable',
      current_version: '2026.12.0',
      latest_version: '2027.1.0',
      latest_tag: 'v2027.1.0',
      prerelease: false,
      update_available: true,
      release_url: '  https://github.com/ReaJason/No-One/releases/tag/v2027.1.0  ',
      signature_checked: true,
      signed: true,
    },
    progress: {
      phase: 'available',
      version: '2027.1.0',
    },
  });
  assert.equal(
    getAppUpdateState().releaseUrl,
    'https://github.com/ReaJason/No-One/releases/tag/v2027.1.0'
  );
  resetAppUpdateStoreForTest();
});
