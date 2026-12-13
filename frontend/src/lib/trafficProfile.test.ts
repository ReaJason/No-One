import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createBlankTrafficProfile,
  estimateMaxEncodedBytes,
  formatTrafficByteLimit,
  hasTrafficProfileDrift,
  isEncodingAllowedForCarrier,
  isRequestCarrierAllowed,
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
  assert.equal(hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: 'aaa' }), false);
  assert.equal(hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: 'bbb' }), true);
  assert.equal(hasTrafficProfileDrift({ traffic_profile_hash: 'aaa', deployed_traffic_hash: '' }), false);
  assert.equal(parseTrafficProfileJSON('   '), undefined);
  assert.throws(() => parseTrafficProfileJSON('{"name":"broken"}'));
});
