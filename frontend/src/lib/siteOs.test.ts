import assert from 'node:assert/strict';
import test from 'node:test';

import { resolveSiteOsDisplay } from './siteOs.ts';

test('returns pending state when neither host_os nor capabilities has OS metadata', () => {
  assert.deepEqual(resolveSiteOsDisplay({}), {
    detected: false,
    family: 'unknown',
    label: '',
    isContainer: false,
  });
  assert.deepEqual(
    resolveSiteOsDisplay({
      host_os: { os_family: 'unknown' },
      capabilities: {
        status: 'ok',
        runtime: { language: 'java', version: '17', os: 'unknown' },
        capabilities: {
          memory_resident: true,
          local_cache_store: 'none',
          websocket_upgrade: false,
          http2_trailers: false,
          chunked_streaming: false,
        },
      },
    }),
    { detected: false, family: 'unknown', label: '', isContainer: false }
  );
});

test('formats Windows hosts using product names and preserves raw metadata in tooltip', () => {
  const srv2022 = resolveSiteOsDisplay({
    host_os: {
      os_family: 'windows',
      os_name: 'Microsoft Windows NT 10.0.20348.0',
      os_version: '10.0.20348',
      arch: 'amd64',
    },
  });
  assert.equal(srv2022.detected, true);
  assert.equal(srv2022.family, 'windows');
  assert.equal(srv2022.label, 'Windows Server 2022');
  assert.equal(srv2022.tooltip, 'Windows Server 2022 · Microsoft Windows NT 10.0.20348.0 · amd64');

  const aspFallback = resolveSiteOsDisplay({
    host_os: {
      os_family: 'windows',
      os_name: 'Windows_NT',
      arch: 'AMD64',
    },
  });
  assert.equal(aspFallback.detected, true);
  assert.equal(aspFallback.family, 'windows');
  assert.equal(aspFallback.label, 'Windows');
  assert.equal(aspFallback.tooltip, 'Windows · Windows_NT · AMD64');
});

test('formats Linux distros, generic Linux kernel versions, and strips build timestamps', () => {
  const debian = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Debian GNU/Linux 12 (bookworm)',
      os_version: '6.8.0-45-generic',
      arch: 'amd64',
    },
  });
  assert.equal(debian.detected, true);
  assert.equal(debian.family, 'linux');
  assert.equal(debian.label, 'Debian GNU/Linux 12 (bookworm)');
  assert.equal(debian.tooltip, 'Debian GNU/Linux 12 (bookworm) · 6.8.0-45-generic · amd64');

  const genericLinux = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Linux',
      os_version: '6.10.14-linuxkit',
    },
  });
  assert.equal(genericLinux.family, 'linux');
  assert.equal(genericLinux.label, 'Linux 6.10.14-linuxkit');

  const dotnetLinux = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Linux 6.8.0-45-generic #45-Ubuntu SMP PREEMPT_DYNAMIC Fri Aug 30 12:02:04 UTC 2024',
    },
  });
  assert.equal(dotnetLinux.family, 'linux');
  assert.equal(dotnetLinux.label, 'Linux 6.8.0-45-generic');
});

test('formats macOS, BSD, and capabilities-only fallback sites', () => {
  const macJava = resolveSiteOsDisplay({
    host_os: {
      os_family: 'darwin',
      os_name: 'Mac OS X',
      os_version: '14.5',
      arch: 'arm64',
    },
  });
  assert.equal(macJava.family, 'darwin');
  assert.equal(macJava.label, 'macOS 14.5');

  const macNode = resolveSiteOsDisplay({
    host_os: {
      os_family: 'darwin',
      os_name: 'Darwin',
      os_version: '24.3.0',
    },
  });
  assert.equal(macNode.family, 'darwin');
  assert.equal(macNode.label, 'Darwin 24.3.0');

  const freebsd = resolveSiteOsDisplay({
    host_os: {
      os_family: 'bsd',
      os_name: 'freebsd',
      os_version: '14.1-RELEASE',
    },
  });
  assert.equal(freebsd.family, 'bsd');
  assert.equal(freebsd.label, 'FreeBSD 14.1-RELEASE');

  const capOnlyNode = resolveSiteOsDisplay({
    capabilities: {
      status: 'ok',
      runtime: { language: 'nodejs', version: '22.0.0', os: 'linux', arch: 'arm64' },
      capabilities: {
        memory_resident: true,
        local_cache_store: 'process_mem',
        websocket_upgrade: true,
        http2_trailers: false,
        chunked_streaming: true,
      },
    },
  });
  assert.equal(capOnlyNode.detected, true);
  assert.equal(capOnlyNode.family, 'linux');
  assert.equal(capOnlyNode.label, 'Linux');
  assert.equal(capOnlyNode.isContainer, false);
});

test('identifies Docker, Kubernetes, and generic container environments', () => {
  const dockerHost = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Linux',
      os_version: '6.10.14-linuxkit',
      arch: 'arm64',
      is_container: true,
      container_runtime: 'docker',
    },
  });
  assert.equal(dockerHost.isContainer, true);
  assert.equal(dockerHost.containerKind, 'docker');
  assert.equal(dockerHost.containerLabel, 'Docker');
  assert.equal(dockerHost.tooltip, 'Linux 6.10.14-linuxkit · Docker · arm64');

  const k8sHost = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Debian GNU/Linux 12 (bookworm)',
      is_container: true,
      container_runtime: 'containerd',
      k8s_detected: true,
    },
  });
  assert.equal(k8sHost.isContainer, true);
  assert.equal(k8sHost.containerKind, 'kubernetes');
  assert.equal(k8sHost.containerLabel, 'Kubernetes');

  const genericContainer = resolveSiteOsDisplay({
    host_os: {
      os_family: 'linux',
      os_name: 'Linux',
      is_container: true,
      container_runtime: 'container',
    },
  });
  assert.equal(genericContainer.isContainer, true);
  assert.equal(genericContainer.containerKind, 'container');
  assert.equal(genericContainer.containerLabel, undefined);
});
