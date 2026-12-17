import assert from 'node:assert/strict';
import test from 'node:test';

import { isTlsEndpointUrl, validateEndpointUrl } from './endpointUrl.ts';

test('validateEndpointUrl accepts http, https, ws, and wss endpoints', () => {
  for (const valid of [
    '',
    '   ',
    'http://127.0.0.1:8080/noone.jsp',
    'https://example.local:8443/api',
    'ws://127.0.0.1:8080/ws',
    'wss://example.local:8443/ws',
    'WS://127.0.0.1:8080/ws',
    'WSS://example.local/ws',
  ]) {
    assert.equal(validateEndpointUrl(valid), '', `expected valid endpoint: ${valid}`);
  }
});

test('validateEndpointUrl rejects unsupported schemes and malformed URLs', () => {
  for (const badProto of ['ftp://127.0.0.1/ws', '127.0.0.1:8080/ws', 'tcp://127.0.0.1:8080']) {
    assert.equal(validateEndpointUrl(badProto), 'protocol', `expected protocol error: ${badProto}`);
  }
  for (const invalid of ['ws://', 'wss:///ws', 'http://[invalid']) {
    assert.equal(validateEndpointUrl(invalid), 'invalid', `expected invalid URL error: ${invalid}`);
  }
  for (const withCreds of [
    'ws://user:pass@127.0.0.1:8080/ws',
    'http://admin@127.0.0.1:8080/noone.jsp',
    'https://:secret@example.local/api',
    'http://@127.0.0.1/api',
  ]) {
    assert.equal(
      validateEndpointUrl(withCreds),
      'credentials',
      `expected credentials error: ${withCreds}`
    );
  }
  for (const withQuery of [
    'wss://127.0.0.1:8443/ws?gate=1',
    'http://127.0.0.1:8080/noone.jsp?token=1',
  ]) {
    assert.equal(validateEndpointUrl(withQuery), 'query', `expected query error: ${withQuery}`);
  }
});

test('isTlsEndpointUrl matches https and wss schemes case-insensitively', () => {
  assert.equal(isTlsEndpointUrl('https://127.0.0.1:8443/api'), true);
  assert.equal(isTlsEndpointUrl('wss://127.0.0.1:8443/ws'), true);
  assert.equal(isTlsEndpointUrl('WSS://example.local/ws'), true);
  assert.equal(isTlsEndpointUrl('http://127.0.0.1:8080/api'), false);
  assert.equal(isTlsEndpointUrl('ws://127.0.0.1:8080/ws'), false);
});
