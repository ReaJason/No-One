import assert from 'node:assert/strict';
import test from 'node:test';

import type {
  BuiltinPluginDescriptor,
  PluginActionHistoryEntry,
  SitePluginsResponse,
} from '@/types';

import {
  collectPluginArgValues,
  getVisiblePluginArgFields,
  initialPluginArgValues,
  validatePluginArgValues,
} from './pluginArgsSchema.ts';
import {
  EXTENSION_PLUGIN_IDS,
  EXTENSION_PLUGIN_META,
  SHIRO_KEY_FALLBACK_SCHEMA,
  WORKBENCH_PLUGIN_OWNERS,
  computeConnectorCacheWatermark,
  extractParentDirectory,
  extractPluginResultOk,
  generateRandomAes128Base64,
  getCustomPlugins,
  getExtensionPlugins,
  getWorkbenchPluginOwner,
  isExtensionDescriptor,
  isWorkbenchOwnedPlugin,
  resolveScriptedPluginDisplay,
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

test('extension plugin catalog deduplicates workbench-owned plugins and preserves canonical order', () => {
  assert.deepEqual(EXTENSION_PLUGIN_IDS, [
    'java.shiro_key',
    'desktop.screenshot',
    'dotnet.config_audit',
    'net.http_download',
    'linux.priv_audit',
  ]);
  assert.deepEqual(WORKBENCH_PLUGIN_OWNERS, {
    'java.bytecode': 'java_exec',
    'java.memory_dump': 'java_inspector',
    'archive.pack': 'files',
    'dotnet.assembly': 'dotnet_exec',
    'dotnet.snippet': 'dotnet_exec',
    'dotnet.interop': 'dotnet_exec',
    'dotnet.bundle': 'dotnet_exec',
  });
  assert.equal(isWorkbenchOwnedPlugin('java.bytecode'), true);
  assert.equal(isWorkbenchOwnedPlugin('java.memory_dump'), true);
  assert.equal(isWorkbenchOwnedPlugin('archive.pack'), true);
  assert.equal(isWorkbenchOwnedPlugin('dotnet.assembly'), true);
  assert.equal(isWorkbenchOwnedPlugin('dotnet.snippet'), true);
  assert.equal(isWorkbenchOwnedPlugin('dotnet.interop'), true);
  assert.equal(isWorkbenchOwnedPlugin('dotnet.bundle'), true);
  assert.equal(isWorkbenchOwnedPlugin('dotnet.native_loader'), false);
  assert.equal(isWorkbenchOwnedPlugin('java.shiro_key'), false);
  assert.equal(getWorkbenchPluginOwner('java.bytecode'), 'java_exec');
  assert.equal(getWorkbenchPluginOwner('java.memory_dump'), 'java_inspector');
  assert.equal(getWorkbenchPluginOwner('archive.pack'), 'files');
  assert.equal(getWorkbenchPluginOwner('dotnet.assembly'), 'dotnet_exec');
  assert.equal(getWorkbenchPluginOwner('dotnet.snippet'), 'dotnet_exec');
  assert.equal(getWorkbenchPluginOwner('dotnet.interop'), 'dotnet_exec');
  assert.equal(getWorkbenchPluginOwner('dotnet.bundle'), 'dotnet_exec');
  assert.equal(getWorkbenchPluginOwner('java.shiro_key'), undefined);

  const builtins = [
    descriptor('cmd.exec', { category: 'builtin', loaded: true }),
    descriptor('net.recon', { category: 'builtin', loaded: true }),
    descriptor('net.http_download'),
    descriptor('java.inspector', { category: 'builtin', loaded: false }),
    descriptor('java.memory_dump'),
    descriptor('java.shiro_key'),
    descriptor('java.bytecode'),
    descriptor('archive.pack'),
    descriptor('dotnet.assembly'),
    descriptor('dotnet.snippet'),
    descriptor('dotnet.interop'),
    descriptor('dotnet.bundle'),
    descriptor('desktop.screenshot'),
    descriptor('dotnet.config_audit'),
    descriptor('java.unknown_extension'),
  ];
  const response = {
    runtime: 'java',
    builtins,
  } as SitePluginsResponse;

  const before = getExtensionPlugins(response).map((item) => item.plugin_id);
  assert.deepEqual(before, [
    'java.shiro_key',
    'desktop.screenshot',
    'dotnet.config_audit',
    'net.http_download',
    'java.unknown_extension',
  ]);
  assert.equal(before.includes('cmd.exec'), false);
  assert.equal(before.includes('net.recon'), false);
  assert.equal(before.includes('java.bytecode'), false);
  assert.equal(before.includes('java.memory_dump'), false);
  assert.equal(before.includes('archive.pack'), false);
  assert.equal(before.includes('dotnet.assembly'), false);
  assert.equal(before.includes('dotnet.snippet'), false);
  assert.equal(before.includes('dotnet.interop'), false);
  assert.equal(before.includes('dotnet.bundle'), false);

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

test('extension descriptors exclude workbench-owned plugins and fall back to known IDs when category is missing', () => {
  const withoutCategory = (pluginId: string): BuiltinPluginDescriptor => {
    const { category: _category, ...rest } = descriptor(pluginId);
    return rest;
  };
  assert.equal(isExtensionDescriptor(descriptor('java.memory_dump')), false);
  assert.equal(isExtensionDescriptor(descriptor('java.bytecode')), false);
  assert.equal(isExtensionDescriptor(descriptor('archive.pack')), false);
  assert.equal(isExtensionDescriptor(withoutCategory('java.memory_dump')), false);
  assert.equal(isExtensionDescriptor(withoutCategory('java.bytecode')), false);
  assert.equal(isExtensionDescriptor(withoutCategory('archive.pack')), false);
  assert.equal(isExtensionDescriptor(withoutCategory('java.shiro_key')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('desktop.screenshot')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('dotnet.config_audit')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('net.http_download')), true);
  assert.equal(isExtensionDescriptor(withoutCategory('cmd.exec')), false);
  assert.equal(isExtensionDescriptor(descriptor('cmd.exec', { category: 'builtin' })), false);
});

test('custom plugin catalog excludes workbench-owned plugins from loaded list and history', () => {
  const response = {
    runtime: 'java',
    cache_mode: 'memory',
    cache_count: 4,
    cache_cap: 16,
    cache_bytes: 4096,
    cache_max_bytes: 1048576,
    max_payload_bytes: 262144,
    builtins: [],
    plugins: [
      { PluginID: 'java.bytecode', PluginVer: '1.1.0', SizeBytes: 1000, Hits: 1, SHA256Hex: 'a' },
      {
        PluginID: 'java.memory_dump',
        PluginVer: '1.1.0',
        SizeBytes: 1000,
        Hits: 2,
        SHA256Hex: 'b',
      },
      { PluginID: 'archive.pack', PluginVer: '1.1.0', SizeBytes: 1000, Hits: 3, SHA256Hex: 'c' },
      { PluginID: 'java.shiro_key', PluginVer: '1.0.0', SizeBytes: 1000, Hits: 1, SHA256Hex: 'd' },
      { PluginID: 'custom.echo', PluginVer: '1.0.0', SizeBytes: 512, Hits: 4, SHA256Hex: 'e' },
    ],
  } satisfies SitePluginsResponse;
  const history = [
    {
      id: '1',
      site_id: 's1',
      action: 'exec',
      plugin_id: 'java.bytecode',
      plugin_ver: '1.1.0',
      result_ok: '1',
      duration_ms: 10,
      created_at: '2026-01-01T00:00:00Z',
    },
    {
      id: '2',
      site_id: 's1',
      action: 'exec',
      plugin_id: 'archive.pack',
      plugin_ver: '1.1.0',
      result_ok: '1',
      duration_ms: 10,
      created_at: '2026-01-01T00:00:00Z',
    },
    {
      id: '3',
      site_id: 's1',
      action: 'exec',
      plugin_id: 'custom.offline_only',
      plugin_ver: '2.0.0',
      result_ok: '1',
      duration_ms: 10,
      created_at: '2026-01-01T00:00:00Z',
    },
  ] satisfies PluginActionHistoryEntry[];

  const custom = getCustomPlugins(response, history);
  assert.deepEqual(
    custom.map((item) => ({ id: item.pluginId, loaded: item.loaded })),
    [
      { id: 'custom.echo', loaded: true },
      { id: 'custom.offline_only', loaded: false },
    ]
  );
});

test('shiro fallback schema and AES-128 key generator match declarative contract', () => {
  const initial = initialPluginArgValues(SHIRO_KEY_FALLBACK_SCHEMA);
  assert.deepEqual(initial, { action: 'show', key: '' });
  assert.deepEqual(
    getVisiblePluginArgFields(SHIRO_KEY_FALLBACK_SCHEMA, initial).map((field) => field.key),
    ['action']
  );
  assert.equal(validatePluginArgValues(SHIRO_KEY_FALLBACK_SCHEMA, initial).length, 0);

  const setEmpty = { ...initial, action: 'set' };
  assert.deepEqual(
    getVisiblePluginArgFields(SHIRO_KEY_FALLBACK_SCHEMA, setEmpty).map((field) => field.key),
    ['action', 'key']
  );
  assert.deepEqual(
    validatePluginArgValues(SHIRO_KEY_FALLBACK_SCHEMA, setEmpty).map((i) => [i.key, i.code]),
    [['key', 'required']]
  );

  const generated = generateRandomAes128Base64();
  assert.equal(Buffer.from(generated, 'base64').length, 16);
  assert.equal(
    validatePluginArgValues(SHIRO_KEY_FALLBACK_SCHEMA, { action: 'set', key: generated }).length,
    0
  );
  assert.deepEqual(
    collectPluginArgValues(SHIRO_KEY_FALLBACK_SCHEMA, { action: 'set', key: generated }),
    { action: 'set', key: generated }
  );
});

test('connector cache watermark prefers connector_cache_count and triggers warning at >= 12/16', () => {
  assert.equal(computeConnectorCacheWatermark(null), null);
  assert.equal(
    computeConnectorCacheWatermark({
      cache_mode: 'ephemeral',
      cache_count: 0,
      cache_cap: 16,
      cache_bytes: 0,
      cache_max_bytes: 0,
    }),
    null
  );

  assert.deepEqual(
    computeConnectorCacheWatermark({
      cache_mode: 'memory',
      cache_count: 2,
      connector_cache_count: 11,
      cache_cap: 16,
      cache_bytes: 2048,
      cache_max_bytes: 16384,
    }),
    {
      used: 11,
      cap: 16,
      percent: 69,
      warning: false,
      bytes: 2048,
      maxBytes: 16384,
    }
  );

  assert.deepEqual(
    computeConnectorCacheWatermark({
      cache_mode: 'memory',
      cache_count: 2,
      connector_cache_count: 12,
      cache_cap: 16,
      cache_bytes: 4096,
      cache_max_bytes: 16384,
    }),
    {
      used: 12,
      cap: 16,
      percent: 75,
      warning: true,
      bytes: 4096,
      maxBytes: 16384,
    }
  );

  // Explicit 0 connector_cache_count must not fall back to cache_count.
  assert.equal(
    computeConnectorCacheWatermark({
      cache_mode: 'memory',
      cache_count: 5,
      connector_cache_count: 0,
      cache_cap: 16,
      cache_bytes: 0,
      cache_max_bytes: 16384,
    })?.used,
    0
  );

  // Older snapshots without connector_cache_count fall back to cache_count.
  assert.deepEqual(
    computeConnectorCacheWatermark({
      cache_mode: 'memory',
      cache_count: 14,
      cache_cap: 16,
      cache_bytes: 8192,
      cache_max_bytes: 16384,
    }),
    {
      used: 14,
      cap: 16,
      percent: 88,
      warning: true,
      bytes: 8192,
      maxBytes: 16384,
    }
  );
});

test('http download extension metadata matches its catalog contract', () => {
  assert.equal(EXTENSION_PLUGIN_IDS.includes('net.http_download'), true);
  assert.equal(EXTENSION_PLUGIN_IDS.at(-1), 'linux.priv_audit');
  assert.deepEqual(EXTENSION_PLUGIN_META['net.http_download'], {
    id: 'net.http_download',
    titleKey: 'plugins.ext_http_download_name',
    descKey: 'plugins.ext_http_download_desc',
    defaultTimeoutMS: 30000,
  });
  assert.deepEqual(EXTENSION_PLUGIN_META['linux.priv_audit'], {
    id: 'linux.priv_audit',
    titleKey: 'plugins.ext_linux_priv_audit_name',
    descKey: 'plugins.ext_linux_priv_audit_desc',
    defaultTimeoutMS: 30000,
  });
});

test('resolveScriptedPluginDisplay localizes built-in Java scripted plugins and preserves custom ones', () => {
  const fakeT = (key: string) => `localized:${key}`;
  assert.deepEqual(
    resolveScriptedPluginDisplay(
      {
        id: 'recipe_agent_detector',
        name: 'Agent & Instrumentation Detector',
        description: 'Detect JVM flags',
      },
      fakeT as never
    ),
    {
      name: 'localized:je.recipe_agent_detector_name',
      description: 'localized:je.recipe_agent_detector_desc',
    }
  );
  assert.deepEqual(
    resolveScriptedPluginDisplay(
      {
        id: 'recipe_memory_secrets_quick',
        name: 'In-Memory Secrets Quick Scan',
        description: 'Dump secrets',
      },
      fakeT as never
    ),
    {
      name: 'localized:plugins.scripted_recipe_memory_secrets_name',
      description: 'localized:plugins.scripted_recipe_memory_secrets_desc',
    }
  );
  assert.deepEqual(
    resolveScriptedPluginDisplay(
      { id: 'custom_user_script', name: 'My Custom Script', description: 'User defined' },
      fakeT as never
    ),
    { name: 'My Custom Script', description: 'User defined' }
  );
});

test('desktop screenshot extension metadata matches its catalog contract', () => {
  assert.deepEqual(EXTENSION_PLUGIN_META['desktop.screenshot'], {
    id: 'desktop.screenshot',
    titleKey: 'plugins.ext_desktop_name',
    descKey: 'plugins.ext_desktop_desc',
    defaultTimeoutMS: 60000,
  });
});

test('dotnet config audit extension metadata matches its catalog contract', () => {
  assert.deepEqual(EXTENSION_PLUGIN_META['dotnet.config_audit'], {
    id: 'dotnet.config_audit',
    titleKey: 'plugins.ext_dotnet_config_audit_name',
    descKey: 'plugins.ext_dotnet_config_audit_desc',
    defaultTimeoutMS: 30000,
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

test('getCustomPlugins excludes script: prefixed scripted plugin history entries', () => {
  const custom = getCustomPlugins(
    {
      runtime: 'java',
      cache_mode: 'memory',
      cache_count: 2,
      cache_cap: 16,
      cache_bytes: 30,
      cache_max_bytes: 2097152,
      max_payload_bytes: 262144,
      builtins: [],
      plugins: [
        { PluginID: 'script:sp_leak', PluginVer: '1.0.0', Hits: 1, SizeBytes: 10, SHA256Hex: '' },
        { PluginID: 'custom.echo', PluginVer: '2.0.0', Hits: 1, SizeBytes: 20, SHA256Hex: '' },
      ],
    },
    [
      {
        id: 'h1',
        site_id: 's1',
        action: 'exec',
        plugin_id: 'script:sp_demo',
        plugin_ver: '1.0.0',
        duration_ms: 12,
        created_at: '2026-12-26T00:00:00Z',
      },
      {
        id: 'h2',
        site_id: 's1',
        action: 'exec',
        plugin_id: 'custom.old',
        plugin_ver: '1.0.0',
        duration_ms: 5,
        created_at: '2026-12-26T00:00:01Z',
      },
    ]
  );
  assert.deepEqual(
    custom.map((item) => item.pluginId),
    ['custom.echo', 'custom.old']
  );
});

test('getExtensionPlugins only shows extension plugins supported on the target site runtime and platform', () => {
  const buildResponse = (
    runtime: string,
    supportedMap: Record<string, { supported: boolean; unsupported_reason?: string }>
  ) =>
    ({
      runtime,
      builtins: [
        descriptor('java.shiro_key', supportedMap['java.shiro_key']),
        descriptor('desktop.screenshot', supportedMap['desktop.screenshot']),
        descriptor('dotnet.config_audit', supportedMap['dotnet.config_audit']),
        descriptor('net.http_download', supportedMap['net.http_download']),
      ],
    }) as SitePluginsResponse;

  // Java site: hides .NET-only dotnet.config_audit
  assert.deepEqual(
    getExtensionPlugins(
      buildResponse('java', {
        'java.shiro_key': { supported: true },
        'desktop.screenshot': { supported: true },
        'dotnet.config_audit': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'net.http_download': { supported: true },
      })
    ).map((item) => item.plugin_id),
    ['java.shiro_key', 'desktop.screenshot', 'net.http_download']
  );

  // Windows .NET site: hides Java-only java.shiro_key
  assert.deepEqual(
    getExtensionPlugins(
      buildResponse('dotnet', {
        'java.shiro_key': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'desktop.screenshot': { supported: true },
        'dotnet.config_audit': { supported: true },
        'net.http_download': { supported: true },
      })
    ).map((item) => item.plugin_id),
    ['desktop.screenshot', 'dotnet.config_audit', 'net.http_download']
  );

  // Linux .NET site: hides both java.shiro_key and Windows-only desktop.screenshot
  assert.deepEqual(
    getExtensionPlugins(
      buildResponse('dotnet', {
        'java.shiro_key': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'desktop.screenshot': { supported: false, unsupported_reason: 'unsupported_platform' },
        'dotnet.config_audit': { supported: true },
        'net.http_download': { supported: true },
      })
    ).map((item) => item.plugin_id),
    ['dotnet.config_audit', 'net.http_download']
  );

  // PHP / Node.js site: only net.http_download is supported
  assert.deepEqual(
    getExtensionPlugins(
      buildResponse('php', {
        'java.shiro_key': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'desktop.screenshot': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'dotnet.config_audit': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'net.http_download': { supported: true },
      })
    ).map((item) => item.plugin_id),
    ['net.http_download']
  );

  // Classic ASP site: zero official extension plugins supported
  assert.deepEqual(
    getExtensionPlugins(
      buildResponse('asp', {
        'java.shiro_key': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'desktop.screenshot': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'dotnet.config_audit': { supported: false, unsupported_reason: 'unsupported_runtime' },
        'net.http_download': { supported: false, unsupported_reason: 'unsupported_runtime' },
      })
    ),
    []
  );
});

test('getCustomPlugins excludes unsupported backend extension descriptors even when present in history', () => {
  const custom = getCustomPlugins(
    {
      runtime: 'dotnet',
      cache_mode: 'memory',
      cache_count: 0,
      cache_cap: 16,
      cache_bytes: 0,
      cache_max_bytes: 2097152,
      max_payload_bytes: 262144,
      builtins: [
        descriptor('java.future_extension', {
          supported: false,
          unsupported_reason: 'unsupported_runtime',
        }),
      ],
      plugins: [],
    },
    [
      {
        id: 'h-future',
        site_id: 's1',
        action: 'exec',
        plugin_id: 'java.future_extension',
        plugin_ver: '1.0.0',
        duration_ms: 1,
        error_message: 'unsupported_runtime',
        created_at: '2026-12-27T00:00:00Z',
      },
      {
        id: 'h-custom',
        site_id: 's1',
        action: 'exec',
        plugin_id: 'custom.dotnet_tool',
        plugin_ver: '1.0.0',
        duration_ms: 8,
        created_at: '2026-12-27T00:00:01Z',
      },
    ]
  );
  assert.deepEqual(
    custom.map((item) => item.pluginId),
    ['custom.dotnet_tool']
  );
});
