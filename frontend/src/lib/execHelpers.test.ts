import assert from 'node:assert/strict';
import test from 'node:test';

import {
  asString,
  asStringArray,
  buildInlinePayloadRequest,
  bytesToBase64,
  formatParamsForEditor,
  isHexLike,
  normalizeArch,
  normalizeBitness,
  normalizeOsFamily,
  parseExecIdList,
  parseExecParams,
  parseExecQueryParams,
} from './execHelpers.ts';

test('bytesToBase64 encodes empty, small, and multi-chunk byte arrays', () => {
  assert.equal(bytesToBase64(new Uint8Array()), '');
  assert.equal(bytesToBase64(new TextEncoder().encode('hello world')), 'aGVsbG8gd29ybGQ=');
  assert.equal(bytesToBase64(new Uint8Array([0x00, 0xff, 0xca, 0xfe])), 'AP/K/g==');

  // Exercise the 8192-byte chunking loop
  const large = new Uint8Array(20000);
  for (let i = 0; i < large.length; i++) {
    large[i] = i & 0xff;
  }
  const encoded = bytesToBase64(large);
  const decoded = Buffer.from(encoded, 'base64');
  assert.equal(decoded.length, large.length);
  assert.deepEqual(new Uint8Array(decoded), large);
});

test('parseExecIdList merges, splits, trims, and deduplicates IDs in order', () => {
  assert.deepEqual(parseExecIdList(''), []);
  assert.deepEqual(parseExecIdList('  , \r\n , '), []);
  assert.deepEqual(parseExecIdList('a, b\nc\r\nd , b'), ['a', 'b', 'c', 'd']);
  assert.deepEqual(parseExecIdList('id-2, id-3', ['id-1, id-2', '  id-0 ']), [
    'id-1',
    'id-2',
    'id-0',
    'id-3',
  ]);
});

test('parseExecParams parses JSON objects and key=value lines', () => {
  assert.deepEqual(parseExecParams(''), { params: {} });
  assert.deepEqual(parseExecParams('   \n  '), { params: {} });

  assert.deepEqual(
    parseExecParams(
      JSON.stringify({
        str: 'val',
        num: 42,
        bool: true,
        nil: null,
        nested: { a: 1 },
        '   ': 'ignored',
      })
    ),
    {
      params: {
        str: 'val',
        num: '42',
        bool: 'true',
        nil: '',
        nested: '{"a":1}',
      },
    }
  );

  assert.deepEqual(parseExecParams('{bad json'), { params: {}, error: 'invalid_json' });
  assert.deepEqual(parseExecParams('foo=bar\n  baz = a=b=c \nno_equals\n=missing_key\n'), {
    params: {
      foo: 'bar',
      baz: 'a=b=c',
    },
  });
});

test('normalizeOsFamily, normalizeArch, and normalizeBitness normalize host metadata', () => {
  assert.equal(normalizeOsFamily('Mac OS X'), 'darwin');
  assert.equal(normalizeOsFamily('Darwin 24.0'), 'darwin');
  assert.equal(normalizeOsFamily('Windows Server 2022'), 'windows');
  assert.equal(normalizeOsFamily('Ubuntu Linux'), 'linux');
  assert.equal(normalizeOsFamily('FreeBSD'), '');
  assert.equal(normalizeOsFamily(null), '');

  assert.equal(normalizeArch('arm64'), 'aarch64');
  assert.equal(normalizeArch('aarch64'), 'aarch64');
  assert.equal(normalizeArch('amd64'), 'x86_64');
  assert.equal(normalizeArch('x86_64'), 'x86_64');
  assert.equal(normalizeArch('i386'), 'x86');
  assert.equal(normalizeArch('x86'), 'x86');
  assert.equal(normalizeArch('i686'), 'x86');
  assert.equal(normalizeArch('mips'), '');
  assert.equal(normalizeArch(undefined), '');

  assert.equal(
    normalizeBitness({ explicitBits: '32', runtimeBitness: 64, normalizedArch: 'x86_64' }),
    '32'
  );
  assert.equal(normalizeBitness({ runtimeBitness: 64, normalizedArch: 'x86' }), '64');
  assert.equal(normalizeBitness({ runtimeBitness: 32, normalizedArch: 'aarch64' }), '32');
  assert.equal(normalizeBitness({ normalizedArch: 'aarch64' }), '64');
  assert.equal(normalizeBitness({ normalizedArch: 'x86_64' }), '64');
  assert.equal(normalizeBitness({ normalizedArch: 'x86' }), '32');
  assert.equal(normalizeBitness({}), '');
});

test('parseExecQueryParams resolves panel and action with subAction fallback', () => {
  const normalize = (raw?: string | null) => {
    if (raw === 'history') return { panel: 'main' as const, subAction: 'open_history' };
    return { panel: 'main' as const };
  };
  assert.deepEqual(parseExecQueryParams('?panel=history', normalize), {
    panel: 'main',
    action: 'open_history',
  });
  assert.deepEqual(parseExecQueryParams('?panel=history&action=%20custom%20', normalize), {
    panel: 'main',
    action: 'custom',
  });
  assert.deepEqual(parseExecQueryParams('?panel=main&action=%20%20', normalize), {
    panel: 'main',
  });
});

test('asString, asStringArray, and formatParamsForEditor handle mixed values', () => {
  assert.equal(asString('abc'), 'abc');
  assert.equal(asString(123), '123');
  assert.equal(asString(false), 'false');
  assert.equal(asString(null, 'fb'), 'fb');
  assert.equal(asString({}), '');

  assert.deepEqual(asStringArray(['a', 2, true, null, '', {}]), ['a', '2', 'true']);
  assert.deepEqual(asStringArray('not-array'), []);

  assert.equal(formatParamsForEditor({ k1: 'v1', k2: 2, k3: true }), 'k1=v1\nk2=2\nk3=true');
  assert.equal(formatParamsForEditor({}), '');
  assert.equal(formatParamsForEditor([]), '');
  assert.equal(formatParamsForEditor(null), '');
});

test('isHexLike detects valid even-length hex strings with optional 0x prefix and whitespace', () => {
  assert.equal(isHexLike('b82a000000c3'), true);
  assert.equal(isHexLike('0xB8 2a\n00 00 00 c3'), true);
  assert.equal(isHexLike(''), false);
  assert.equal(isHexLike('   '), false);
  assert.equal(isHexLike('abc'), false);
  assert.equal(isHexLike('uCoAAADD'), false);
});

test('buildInlinePayloadRequest prioritizes payload_path and classifies hex vs base64', () => {
  assert.deepEqual(buildInlinePayloadRequest(' /tmp/payload.bin ', 'b82a000000c3'), {
    payload_path: '/tmp/payload.bin',
    payload_hex: undefined,
    payload_b64: undefined,
  });
  assert.deepEqual(buildInlinePayloadRequest('', '  b82a000000c3  '), {
    payload_path: undefined,
    payload_hex: 'b82a000000c3',
    payload_b64: undefined,
  });
  assert.deepEqual(buildInlinePayloadRequest('  ', ' uCoAAADD '), {
    payload_path: undefined,
    payload_hex: undefined,
    payload_b64: 'uCoAAADD',
  });
  assert.deepEqual(buildInlinePayloadRequest('', ''), {
    payload_path: undefined,
    payload_hex: undefined,
    payload_b64: '',
  });
});
