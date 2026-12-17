import assert from 'node:assert/strict';
import test from 'node:test';

import {
  cloneDefaultProxyPresets,
  DEFAULT_PROXY_PRESETS,
  findMatchingProxyPreset,
  formatProxyPresetEndpointBadge,
  formatProxyPresetScheme,
  isDefaultProxyPresets,
  loadProxyPresets,
  parseProxyPresetsPayload,
  parseProxyPresetsValue,
  reconcileProxyPresetEdit,
  saveProxyPresets,
  validateProxyPresetUrl,
} from './proxyPresets.ts';

test('DEFAULT_PROXY_PRESETS defines unique valid proxy URLs including Burp and Proxyman', () => {
  const ids = new Set<string>();
  const urls = new Set<string>();

  for (const preset of DEFAULT_PROXY_PRESETS) {
    assert.ok(preset.id.length > 0);
    assert.ok(!ids.has(preset.id), `duplicate preset id: ${preset.id}`);
    ids.add(preset.id);

    const validated = validateProxyPresetUrl(preset.url);
    assert.equal(validated.valid, true, `invalid default preset URL: ${preset.url}`);
    if (validated.valid) {
      assert.equal(validated.normalizedUrl, preset.url);
    }

    assert.ok(!urls.has(preset.url), `duplicate preset url: ${preset.url}`);
    urls.add(preset.url);
  }

  assert.equal(findMatchingProxyPreset('http://127.0.0.1:8080')?.id, 'burp');
  assert.equal(findMatchingProxyPreset('http://127.0.0.1:9090')?.id, 'proxyman');
  assert.equal(findMatchingProxyPreset('socks5://127.0.0.1:1080')?.id, 'socks5');
  assert.equal(findMatchingProxyPreset('socks5h://127.0.0.1:1080')?.id, 'socks5h');
});

test('validateProxyPresetUrl enforces supported schemes and rejects credentials or paths', () => {
  assert.deepEqual(validateProxyPresetUrl('  HTTP://127.0.0.1:8080/  '), {
    valid: true,
    normalizedUrl: 'http://127.0.0.1:8080',
  });
  assert.deepEqual(validateProxyPresetUrl('socks5h://10.0.0.5:1080'), {
    valid: true,
    normalizedUrl: 'socks5h://10.0.0.5:1080',
  });
  assert.deepEqual(validateProxyPresetUrl(''), { valid: false, error: 'empty' });
  assert.deepEqual(validateProxyPresetUrl('ftp://127.0.0.1:21'), {
    valid: false,
    error: 'unsupported_scheme',
  });
  assert.deepEqual(validateProxyPresetUrl('http://user:pass@127.0.0.1:8080'), {
    valid: false,
    error: 'has_credentials',
  });
  assert.deepEqual(validateProxyPresetUrl('http://127.0.0.1:8080/proxy'), {
    valid: false,
    error: 'has_path_or_query',
  });
  assert.deepEqual(validateProxyPresetUrl('http://127.0.0.1:8080?x=1'), {
    valid: false,
    error: 'has_path_or_query',
  });
  assert.deepEqual(validateProxyPresetUrl('not-a-url'), { valid: false, error: 'invalid_url' });
});

test('parseProxyPresetsPayload reports corrupted payloads instead of silently restoring defaults', () => {
  assert.deepEqual(parseProxyPresetsPayload('{not-json'), {
    presets: [],
    error: 'invalid_json',
    invalidCount: 0,
    corrupted: true,
  });

  assert.deepEqual(parseProxyPresetsValue(null), {
    presets: [],
    error: 'invalid_root',
    invalidCount: 0,
    corrupted: true,
  });

  assert.deepEqual(parseProxyPresetsPayload('{"presets":[]}'), {
    presets: [],
    error: 'invalid_root',
    invalidCount: 0,
    corrupted: true,
  });

  assert.deepEqual(parseProxyPresetsValue([]), {
    presets: [],
    invalidCount: 0,
    corrupted: false,
  });

  const partial = parseProxyPresetsValue([
    { id: 'corp', name: 'Corp Proxy', url: 'HTTPS://proxy.corp:3128/' },
    { id: 'dup-url', name: 'Duplicate', url: 'https://proxy.corp:3128' },
    { id: 'secret', name: 'Bad Creds', url: 'http://ops:secret@127.0.0.1:8080' },
  ]);
  assert.deepEqual(partial, {
    presets: [
      { id: 'corp', name: 'Corp Proxy', url: 'https://proxy.corp:3128', builtin: undefined },
    ],
    error: 'partial_invalid',
    invalidCount: 2,
    corrupted: true,
  });

  assert.equal(isDefaultProxyPresets(cloneDefaultProxyPresets()), true);
  assert.equal(isDefaultProxyPresets(partial.presets), false);
});

test('formatProxyPresetEndpointBadge and findMatchingProxyPreset work with custom presets', () => {
  assert.equal(formatProxyPresetEndpointBadge('http://127.0.0.1:8080'), ':8080');
  assert.equal(formatProxyPresetEndpointBadge('socks5://10.20.30.40:1080'), '10.20.30.40:1080');
  assert.equal(formatProxyPresetScheme('socks5h://127.0.0.1:1080'), 'SOCKS5H');

  const customList = [
    ...cloneDefaultProxyPresets(),
    { id: 'corp', name: 'Corp', url: 'socks5h://10.20.30.40:1080' },
  ];
  assert.equal(findMatchingProxyPreset('  HTTP://127.0.0.1:8080/  ', customList)?.id, 'burp');
  assert.equal(findMatchingProxyPreset('socks5h://10.20.30.40:1080/', customList)?.id, 'corp');
  assert.equal(findMatchingProxyPreset('http://user:pass@127.0.0.1:8080', customList), null);
});

test('reconcileProxyPresetEdit merges non-conflicting cross-window changes and flags same-field conflicts', () => {
  const base = { id: 'burp', name: 'Burp', url: 'http://127.0.0.1:8080', builtin: true };

  // No remote changes -> plain update
  assert.deepEqual(
    reconcileProxyPresetEdit(base, base, { name: 'Burp Local', url: 'http://127.0.0.1:8080' }),
    {
      status: 'updated',
      preset: { id: 'burp', name: 'Burp Local', url: 'http://127.0.0.1:8080', builtin: true },
      preservedRemoteFields: [],
    }
  );

  // Window 1 edits name, Window 2 edits URL -> auto-merge both changes
  const remoteUrlEdited = { ...base, url: 'http://127.0.0.1:8081' };
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteUrlEdited, {
      name: 'Burp Lab',
      url: 'http://127.0.0.1:8080',
    }),
    {
      status: 'merged',
      preset: { id: 'burp', name: 'Burp Lab', url: 'http://127.0.0.1:8081', builtin: true },
      preservedRemoteFields: ['url'],
    }
  );

  // Window 1 edits URL, Window 2 edits name -> auto-merge both changes
  const remoteNameEdited = { ...base, name: 'Burp Shared' };
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteNameEdited, {
      name: '  Burp  ',
      url: 'http://127.0.0.1:8082',
    }),
    {
      status: 'merged',
      preset: { id: 'burp', name: 'Burp Shared', url: 'http://127.0.0.1:8082', builtin: true },
      preservedRemoteFields: ['name'],
    }
  );

  // Window 1 submits unchanged values (modulo URL casing/trailing slash) -> keeps remote edits
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteUrlEdited, {
      name: 'Burp',
      url: 'HTTP://127.0.0.1:8080/',
    }),
    {
      status: 'merged',
      preset: { id: 'burp', name: 'Burp', url: 'http://127.0.0.1:8081', builtin: true },
      preservedRemoteFields: ['url'],
    }
  );

  // Both windows make identical edits -> no conflict
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteUrlEdited, {
      name: 'Burp',
      url: 'http://127.0.0.1:8081',
    }),
    {
      status: 'updated',
      preset: { id: 'burp', name: 'Burp', url: 'http://127.0.0.1:8081', builtin: true },
      preservedRemoteFields: [],
    }
  );

  // Partial conflict: Window 2 changed both fields, Window 1 changed only URL
  const remoteBothEdited = { ...base, name: 'Burp Remote', url: 'http://127.0.0.1:8089' };
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteBothEdited, {
      name: 'Burp',
      url: 'http://127.0.0.1:8081',
    }),
    {
      status: 'conflict',
      latest: remoteBothEdited,
      conflictFields: ['url'],
      mergedDraft: {
        name: 'Burp Remote',
        url: 'http://127.0.0.1:8081',
      },
    }
  );

  // Full conflict: both windows changed both fields differently
  assert.deepEqual(
    reconcileProxyPresetEdit(base, remoteBothEdited, {
      name: 'Burp Local',
      url: 'http://127.0.0.1:8081',
    }),
    {
      status: 'conflict',
      latest: remoteBothEdited,
      conflictFields: ['name', 'url'],
      mergedDraft: {
        name: 'Burp Local',
        url: 'http://127.0.0.1:8081',
      },
    }
  );
});

test('loadProxyPresets and saveProxyPresets return explicit failures without silently falling back', () => {
  assert.deepEqual(loadProxyPresets(), {
    presets: [],
    error: 'storage_unavailable',
    invalidCount: 0,
    corrupted: false,
  });

  const invalidSave = saveProxyPresets([
    { id: 'bad', name: 'Invalid', url: 'http://user:pass@127.0.0.1:8080' },
  ]);
  assert.deepEqual(invalidSave, { ok: false, error: 'invalid_data' });

  const result = saveProxyPresets(cloneDefaultProxyPresets());
  assert.deepEqual(result, { ok: false, error: 'storage_unavailable' });
});
