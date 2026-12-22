import assert from 'node:assert/strict';
import test from 'node:test';

import type { BuiltinPluginDescriptor, SitePluginsResponse } from '@/types';

import { getExtensionPlugins, isExtensionDescriptor } from './pluginCatalog.ts';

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

test('extension plugin left catalog includes memory dump, bytecode, Shiro key and archive pack before and after loading', () => {
  const builtins = [
    descriptor('cmd.exec', { category: 'builtin', loaded: true }),
    descriptor('net.recon', { category: 'builtin', loaded: true }),
    descriptor('java.memory_dump'),
    descriptor('java.shiro_key'),
    descriptor('java.bytecode'),
    descriptor('archive.pack'),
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
  assert.equal(isExtensionDescriptor(withoutCategory('cmd.exec')), false);
  assert.equal(isExtensionDescriptor(descriptor('cmd.exec', { category: 'builtin' })), false);
});
