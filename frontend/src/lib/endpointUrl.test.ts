import assert from 'node:assert/strict';
import test from 'node:test';

import {
  canNormalizeDubboEndpoint,
  endpointPlaceholderForProtocol,
  isTlsEndpointUrl,
  normalizeDubboEndpointUrl,
  validateEndpointUrl,
} from './endpointUrl.ts';

test('validateEndpointUrl accepts http, https, ws, wss, and dubbo endpoints', () => {
  for (const valid of [
    '',
    '   ',
    'http://127.0.0.1:8080/noone.jsp',
    'https://example.local:8443/api',
    'ws://127.0.0.1:8080/ws',
    'wss://example.local:8443/ws',
    'WS://127.0.0.1:8080/ws',
    'WSS://example.local/ws',
    'dubbo://127.0.0.1:20880',
    'dubbo://[::1]:20880/',
  ]) {
    assert.equal(validateEndpointUrl(valid), '', `expected valid endpoint: ${valid}`);
  }
});

test('validateEndpointUrl rejects unsupported schemes and malformed URLs', () => {
  for (const badProto of ['ftp://127.0.0.1/ws', '127.0.0.1:8080/ws', 'tcp://127.0.0.1:8080']) {
    assert.equal(validateEndpointUrl(badProto), 'protocol', `expected protocol error: ${badProto}`);
  }
  for (const invalid of ['ws://', 'wss:///ws', 'http://[invalid', 'dubbo://127.0.0.1']) {
    assert.equal(validateEndpointUrl(invalid), 'invalid', `expected invalid URL error: ${invalid}`);
  }
  for (const invalidDubbo of [
    'dubbo://127.0.0.1:20880/path',
    'dubbo://127.0.0.1:20880/#fragment',
    'dubbo://10.0.0.1:20880/com.example.DemoService?version=1.0.0',
  ]) {
    assert.equal(
      validateEndpointUrl(invalidDubbo),
      'dubbo',
      `expected Dubbo URL error: ${invalidDubbo}`
    );
  }
  for (const withCreds of [
    'ws://user:pass@127.0.0.1:8080/ws',
    'http://admin@127.0.0.1:8080/noone.jsp',
    'https://:secret@example.local/api',
    'http://@127.0.0.1/api',
    'dubbo://user@127.0.0.1:20880',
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

test('normalizeDubboEndpointUrl reduces registry URLs to dialable endpoints', () => {
  assert.equal(
    normalizeDubboEndpointUrl(
      'dubbo://10.0.0.1:20880/com.example.DemoService?version=1.0.0&group=blue'
    ),
    'dubbo://10.0.0.1:20880'
  );
  assert.equal(normalizeDubboEndpointUrl('dubbo://[::1]:20880/Service'), 'dubbo://[::1]:20880');
  assert.equal(normalizeDubboEndpointUrl('dubbo://10.0.0.1'), null);
  assert.equal(normalizeDubboEndpointUrl('dubbo://user:pass@10.0.0.1:20880/Service'), null);
  assert.equal(normalizeDubboEndpointUrl('http://10.0.0.1:8080'), null);
});

test('canNormalizeDubboEndpoint is false for already-valid endpoints and true only for normalizable invalid Dubbo URLs', () => {
  assert.equal(canNormalizeDubboEndpoint('dubbo://127.0.0.1:20880'), false);
  assert.equal(canNormalizeDubboEndpoint('dubbo://127.0.0.1:20880/'), false);
  assert.equal(canNormalizeDubboEndpoint('dubbo://[::1]:20880/'), false);
  assert.equal(
    canNormalizeDubboEndpoint('dubbo://10.0.0.1:20880/com.example.DemoService?version=1.0.0'),
    true
  );
  assert.equal(canNormalizeDubboEndpoint('dubbo://[::1]:20880/Service'), true);
  assert.equal(canNormalizeDubboEndpoint('dubbo://10.0.0.1'), false);
  assert.equal(canNormalizeDubboEndpoint('dubbo://user:pass@10.0.0.1:20880/Service'), false);
  assert.equal(canNormalizeDubboEndpoint('http://10.0.0.1:8080/api'), false);
});

test('isTlsEndpointUrl matches https and wss schemes case-insensitively', () => {
  assert.equal(isTlsEndpointUrl('https://127.0.0.1:8443/api'), true);
  assert.equal(isTlsEndpointUrl('wss://127.0.0.1:8443/ws'), true);
  assert.equal(isTlsEndpointUrl('WSS://example.local/ws'), true);
  assert.equal(isTlsEndpointUrl('http://127.0.0.1:8080/api'), false);
  assert.equal(isTlsEndpointUrl('ws://127.0.0.1:8080/ws'), false);
});

test('endpointPlaceholderForProtocol adapts placeholder to dubbo, ws, and http protocols', () => {
  assert.equal(
    endpointPlaceholderForProtocol('http://127.0.0.1:3000/', 'ws'),
    'ws://127.0.0.1:3000/'
  );
  assert.equal(
    endpointPlaceholderForProtocol('https://127.0.0.1:5001/', 'ws'),
    'wss://127.0.0.1:5001/'
  );
  assert.equal(
    endpointPlaceholderForProtocol('http://127.0.0.1:8080/noone.jsp', 'ws'),
    'ws://127.0.0.1:8080/ws'
  );
  assert.equal(
    endpointPlaceholderForProtocol('http://127.0.0.1:8080/noone.jsp', 'dubbo'),
    'dubbo://127.0.0.1:20880'
  );
  assert.equal(
    endpointPlaceholderForProtocol('http://127.0.0.1:3000/', 'http'),
    'http://127.0.0.1:3000/'
  );
});
