import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createBlankTrafficProfile,
  effectiveTrafficProtocol,
  estimateMaxEncodedBytes,
  formatTrafficByteLimit,
  hasTrafficProfileDrift,
  isEncodingAllowedForCarrier,
  isNativeWebSocketSite,
  isRawWebSocketComponent,
  isRequestCarrierAllowed,
  isTrafficProfileCompatibleWithProtocol,
  isWebSocketEndpointUrl,
  parseTrafficProfileJSON,
  sanitizeTrafficProfile,
} from './trafficProfile.ts';

test('request carrier and encoding compatibility matrix enforces protocol rules', () => {
  assert.equal(isRequestCarrierAllowed('GET', 'raw_body'), false);
  assert.equal(isRequestCarrierAllowed('GET', 'template'), false);
  assert.equal(isRequestCarrierAllowed('GET', 'form_field'), false);
  assert.equal(isRequestCarrierAllowed('GET', 'header'), true);
  assert.equal(isRequestCarrierAllowed('GET', 'cookie'), true);
  assert.equal(isRequestCarrierAllowed('GET', 'query'), true);
  assert.equal(isRequestCarrierAllowed('POST', 'raw_body'), true);

  assert.equal(isEncodingAllowedForCarrier('raw_body', 'raw'), true);
  assert.equal(isEncodingAllowedForCarrier('template', 'raw'), false);
  assert.equal(isEncodingAllowedForCarrier('template', 'base64'), true);
  assert.equal(isEncodingAllowedForCarrier('header', 'base64'), false);
  assert.equal(isEncodingAllowedForCarrier('header', 'base64url'), true);
  assert.equal(isEncodingAllowedForCarrier('cookie', 'hex'), true);
  assert.equal(isEncodingAllowedForCarrier('query', 'raw'), false);
});

test('sanitizeTrafficProfile repairs incompatible GET body carriers and missing fields', () => {
  const blank = createBlankTrafficProfile('Custom');
  blank.request.method = 'GET';
  blank.request.carrier = { type: 'raw_body' };
  blank.request.encoding = 'raw';

  const sanitized = sanitizeTrafficProfile(blank);
  assert.equal(sanitized.request.carrier.type, 'header');
  assert.equal(sanitized.request.encoding, 'base64url');
  assert.equal(sanitized.request.carrier.field_name, 'X-Trace-Payload');
});

test('estimateMaxEncodedBytes and formatTrafficByteLimit respect carrier caps', () => {
  assert.equal(estimateMaxEncodedBytes('base64url', 'header'), 4096);
  assert.equal(formatTrafficByteLimit(4096), '4 KiB');
  assert.equal(estimateMaxEncodedBytes('raw', 'raw_body'), 5 * 1024 * 1024);
  assert.ok(estimateMaxEncodedBytes('base64url', 'template', 64) > 6 * 1024 * 1024);
  assert.equal(estimateMaxEncodedBytes('hex', 'multipart_field'), 10 * 1024 * 1024 + 64 * 1024);
});

test('hasTrafficProfileDrift and parseTrafficProfileJSON handle boundaries', () => {
  assert.equal(
    hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: 'aaa' }),
    false
  );
  assert.equal(
    hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: 'bbb' }),
    true
  );
  assert.equal(
    hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: '' }),
    false
  );
  assert.equal(parseTrafficProfileJSON('   '), undefined);
  assert.throws(() => parseTrafficProfileJSON('{"name":"broken"}'));
});

test('ws traffic profile helpers enforce ws-only carriers, method, and match locations', () => {
  assert.equal(isRawWebSocketComponent('raw_websocket'), true);
  assert.equal(isRawWebSocketComponent('jakarta_raw_websocket'), true);
  assert.equal(isRawWebSocketComponent('filter'), false);
  assert.equal(isWebSocketEndpointUrl('ws://127.0.0.1:8080/ws'), true);
  assert.equal(isWebSocketEndpointUrl('WSS://example.local/ws'), true);
  assert.equal(isWebSocketEndpointUrl('https://example.local/api'), false);
  assert.equal(isNativeWebSocketSite({ endpoint: 'ws://127.0.0.1:8080/ws' }), true);
  assert.equal(isNativeWebSocketSite({ endpoint: 'wss://127.0.0.1:8443/ws' }), true);
  assert.equal(
    isNativeWebSocketSite({
      endpoint: 'http://127.0.0.1:8080/ws',
      capabilities: {
        status: 'ok',
        runtime: { language: 'java', version: '17' },
        capabilities: {
          memory_resident: true,
          local_cache_store: 'collectible_loader',
          websocket_upgrade: true,
          http2_trailers: false,
          chunked_streaming: false,
          host_track: 'java_raw_ws',
        },
      },
    }),
    true
  );
  assert.equal(
    isNativeWebSocketSite({
      endpoint: 'http://127.0.0.1:8080/noone.jsp',
      capabilities: {
        status: 'ok',
        runtime: { language: 'java', version: '17' },
        capabilities: {
          memory_resident: true,
          local_cache_store: 'collectible_loader',
          websocket_upgrade: false,
          http2_trailers: false,
          chunked_streaming: true,
          host_track: 'java_servlet',
        },
      },
    }),
    false
  );

  const wsProfile = createBlankTrafficProfile('WS Custom', 'desc', 'ws');
  assert.equal(effectiveTrafficProtocol(wsProfile), 'ws');
  assert.equal(isTrafficProfileCompatibleWithProtocol(wsProfile, 'ws'), true);
  assert.equal(isTrafficProfileCompatibleWithProtocol(wsProfile, 'http'), false);
  assert.equal(wsProfile.request.method, 'POST');
  assert.equal(wsProfile.request.carrier.type, 'raw_body');

  const httpProfile = createBlankTrafficProfile('HTTP Custom');
  assert.equal(effectiveTrafficProtocol(httpProfile), 'http');
  assert.equal(isTrafficProfileCompatibleWithProtocol(httpProfile, 'http'), true);
  assert.equal(isTrafficProfileCompatibleWithProtocol(httpProfile, 'ws'), false);

  const mutated = {
    ...wsProfile,
    request: {
      ...wsProfile.request,
      method: 'GET' as const,
      carrier: { type: 'form_field' as const, field_name: 'payload' },
      match: [
        { location: 'header' as const, name: 'X-WS-Channel', op: 'exact' as const, value: 'live' },
        { location: 'content_type' as const, name: '', op: 'contains' as const, value: 'json' },
      ],
    },
    response: {
      ...wsProfile.response,
      carrier: { type: 'header' as const, field_name: 'X-Ack' },
    },
  };
  const sanitized = sanitizeTrafficProfile(mutated);
  assert.equal(sanitized.request.method, 'POST');
  assert.equal(sanitized.request.carrier.type, 'raw_body');
  assert.equal(sanitized.response.carrier.type, 'raw_body');
  assert.deepEqual(
    sanitized.request.match?.map((r) => r.location),
    ['header']
  );
});
