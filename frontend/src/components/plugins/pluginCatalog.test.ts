import assert from 'node:assert/strict';
import test from 'node:test';

import type { BuiltinPluginDescriptor, SitePluginsResponse } from '@/types';

import {
  EXTENSION_PLUGIN_IDS,
  EXTENSION_PLUGIN_META,
  extractParentDirectory,
  extractPluginResultOk,
  getExtensionPlugins,
  isExtensionDescriptor,
  unsupportedReasonKey,
} from './pluginCatalog.ts';

function descriptor(plugin_id: string, overrides: Partial<BuiltinPluginDescriptor> = {}) {
  return {
    plugin_id,
    plugin_ver: '1.0.0',
    category: 'extension',
    description: '',
    supported: true,
    size_bytes: 123,
    loaded: false,
    ...overrides,
  } satisfies BuiltinPluginDescriptor;
}

test('extension plugin left catalog keeps the canonical catalog order before and after loading', () => {
  const builtins = [
    descriptor('cmd.exec', { category: 'builtin', loaded: true }),
    descriptor('net.recon', { category: 'builtin', loaded: true }),
    descriptor('net.http_download'),
    descriptor('java.inspector', { category: 'builtin', loaded: false }),
    descriptor('java.memory_dump'),
    descriptor('java.shiro_key'),
    descriptor('java.bytecode'),
    descriptor('archive.pack'),
    descriptor('desktop.screenshot'),
    descriptor('java.unknown_extension'),
  ];
  const response = {
    runtime: 'java',
    builtins,
  } as SitePluginsResponse;

  const before = getExtensionPlugins(response).map((item) => item.plugin_id);
  assert.deepEqual(before, [
    'java.memory_dump',
    'java.shiro_key',
    'java.bytecode',
    'archive.pack',
    'desktop.screenshot',
    'net.http_download',
    'java.unknown_extension',
  ]);
  assert.equal(before.includes('cmd.exec'), false);
  assert.equal(before.includes('net.recon'), false);

  // Loading a plugin flips only `loaded`; the left catalog must not lose it.
  const loaded = {
    ...response,
    builtins: builtins.map((item) => ({ ...item, loaded: item.plugin_id !== 'cmd.exec' })),
  };
  assert.deepEqual(
    getExtensionPlugins(loaded).map((item) => item.plugin_id),
    before
  );
});

test('extension descriptors fall back to known plugin IDs when category is missing', () => {
  const withoutCategory = (pluginId: string): BuiltinPluginDescriptor => {
    const { category: _category, ...rest } = descriptor(pluginId);
    return rest;
  };
  assert.equal(isExtensionDescriptor(withoutCategory('java.memory_dump')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('java.bytecode')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('java.shiro_key')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('archive.pack')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('desktop.screenshot')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('net.http_download')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('cmd.exec')), false);
  assert.equal(isExtensionDescriptor(descriptor('cmd.exec', { category: 'builtin' })), false);
});

test('http download extension metadata matches its catalog contract', () => {
  assert.equal(EXTENSION_PLUGIN_IDS.at(-1), 'net.http_download');
  assert.deepEqual(EXTENSION_PLUGIN_META['net.http_download'], {
    id: 'net.http_download',
    titleKey: 'plugins.ext_http_download_name',
    descKey: 'plugins.ext_http_download_desc',
    defaultTimeoutMS: 30000,
  });
});

test('desktop screenshot extension metadata matches its catalog contract', () => {
  assert.deepEqual(EXTENSION_PLUGIN_META['desktop.screenshot'], {
    id: 'desktop.screenshot',
    titleKey: 'plugins.ext_desktop_name',
    descKey: 'plugins.ext_desktop_desc',
    defaultTimeoutMS: 60000,
  });
});

test('extractParentDirectory normalizes POSIX, drive, and UNC paths', () => {
  assert.equal(extractParentDirectory('/tmp//dir/file.bin'), '/tmp/dir');
  assert.equal(extractParentDirectory('///file.bin'), '/');
  assert.equal(extractParentDirectory('C:\\\\Downloads\\\\pkg.zip'), 'C:\\Downloads');
  assert.equal(extractParentDirectory('C:\\\\\\pkg.zip'), 'C:\\');
  assert.equal(extractParentDirectory('\\\\server\\share\\dir\\pkg.zip'), '\\\\server\\share\\dir');
  assert.equal(extractParentDirectory('\\\\server\\share\\pkg.zip'), '\\\\server\\share');
  assert.equal(extractParentDirectory('\\\\server\\share'), '\\\\server\\share');
});

test('unsupportedReasonKey maps known reasons and falls back to unknown', () => {
  assert.equal(unsupportedReasonKey('unsupported_runtime'), 'plugins.unsupported_reason_runtime');
  assert.equal(unsupportedReasonKey('unsupported_platform'), 'plugins.unsupported_reason_platform');
  assert.equal(unsupportedReasonKey('target_os_unknown'), 'plugins.unsupported_reason_os_unknown');
  assert.equal(unsupportedReasonKey(''), 'plugins.unsupported_reason_unknown');
  assert.equal(unsupportedReasonKey(undefined), 'plugins.unsupported_reason_unknown');
});

test('extractPluginResultOk recognizes lazy summary failure metadata', () => {
  assert.deepEqual(
    extractPluginResultOk({
      ok: '0',
      error_code: 'capability_unavailable',
      error_message: 'JVM is headless',
    }),
    {
      ok: false,
      errorCode: 'capability_unavailable',
      errorMessage: 'JVM is headless',
    }
  );
  assert.deepEqual(extractPluginResultOk({ ok: '1' }), { ok: true });
});
