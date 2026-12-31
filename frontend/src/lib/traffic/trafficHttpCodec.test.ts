import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatRawHttpRequest,
  formatRawHttpResponse,
  parseRawHttpRequestToProfile,
  parseRawHttpResponseToProfile,
} from './trafficHttpCodec.ts';
import type { TrafficProfile } from '../../types.ts';

const BUILTIN_FIXTURES: TrafficProfile[] = [
  {
    id: 'nnep-http-raw-v1',
    name: 'Raw HTTP Binary',
    builtin: true,
    hash: 'h1',
    request: {
      method: 'POST',
      content_type: 'application/octet-stream',
      carrier: { type: 'raw_body' },
      encoding: 'raw',
    },
    response: {
      status_code: 200,
      content_type: 'application/octet-stream',
      carrier: { type: 'raw_body' },
      encoding: 'raw',
    },
  },
  {
    id: 'nnep-json-api-v1',
    name: 'JSON REST API Envelope',
    builtin: true,
    hash: 'h2',
    request: {
      method: 'POST',
      content_type: 'application/json',
      match: [{ location: 'header', name: 'X-Api-Channel', op: 'exact', value: 'sync' }],
      headers: { 'X-Api-Channel': 'sync', 'X-Request-Id': '{{uuid}}' },
      carrier: {
        type: 'template',
        template:
          '{"meta":{"ts":"{{timestamp_ms}}","reqId":"{{uuid}}","nonce":"{{rand_hex:12-24}}"},"data":"{{payload}}"}',
      },
      encoding: 'base64url',
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: { type: 'template', template: '{"code":0,"msg":"ok","data":"{{payload}}"}' },
      encoding: 'base64url',
      fallback_body: '{"code":0,"msg":"ok","data":null}',
    },
  },
  {
    id: 'nnep-json-stealth-v1',
    name: 'JSON Stealth Envelope',
    builtin: true,
    hash: 'h2s',
    request: {
      method: 'POST',
      content_type: 'application/json',
      match: [{ location: 'header', name: 'X-Api-Channel', op: 'exact', value: 'sync' }],
      headers: {
        'X-Api-Channel': 'sync',
        'X-Request-Id': '{{uuid}}',
        'X-Correlation-Id': '{{rand_hex:12-24}}',
      },
      carrier: {
        type: 'template',
        template:
          '{"meta":{"ts":"{{timestamp_ms}}","reqId":"{{uuid}}","nonce":"{{rand_hex:12-24}}"},"data":"{{payload}}","pad":"{{rand_hex:16-64}}"}',
      },
      encoding: 'base64url',
      chunk_delay_min_ms: 10,
      chunk_delay_max_ms: 60,
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: { type: 'template', template: '{"code":0,"msg":"ok","data":"{{payload}}"}' },
      encoding: 'base64url',
      fallback_body: '{"code":0,"msg":"ok","data":null}',
    },
  },
  {
    id: 'nnep-form-submit-v1',
    name: 'Form URL-Encoded Submit',
    builtin: true,
    hash: 'h3',
    request: {
      method: 'POST',
      content_type: 'application/x-www-form-urlencoded',
      match: [
        { location: 'header', name: 'X-Requested-With', op: 'exact', value: 'XMLHttpRequest' },
      ],
      headers: { 'X-Requested-With': 'XMLHttpRequest', 'X-Request-Id': '{{uuid}}' },
      carrier: {
        type: 'form_field',
        field_name: 'payload',
        extra_fields: { action: 'submit', nonce: '{{rand_hex:12-24}}', ts: '{{timestamp_ms}}' },
      },
      encoding: 'base64url',
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: { type: 'template', template: '{"ok":true,"result":"{{payload}}"}' },
      encoding: 'base64url',
    },
  },
  {
    id: 'nnep-multipart-upload-v1',
    name: 'Multipart File Upload',
    builtin: true,
    hash: 'h4',
    request: {
      method: 'POST',
      content_type: 'multipart/form-data',
      match: [{ location: 'header', name: 'X-Upload-Mode', op: 'exact', value: 'chunk' }],
      headers: { 'X-Upload-Mode': 'chunk', 'X-Request-Id': '{{uuid}}' },
      carrier: {
        type: 'multipart_field',
        field_name: 'file',
        file_name: 'blob.bin',
        part_content_type: 'application/octet-stream',
        extra_fields: { nonce: '{{rand_hex:12-24}}', ts: '{{timestamp_ms}}' },
      },
      encoding: 'raw',
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: { type: 'template', template: '{"uploaded":true,"token":"{{payload}}"}' },
      encoding: 'base64url',
    },
  },
  {
    id: 'nnep-get-header-v1',
    name: 'GET Header/Cookie Probe',
    builtin: true,
    hash: 'h5',
    request: {
      method: 'GET',
      headers: { 'X-Request-Id': '{{uuid}}' },
      query_params: { _: '{{rand_hex:8-16}}' },
      match: [{ location: 'header', name: 'X-Trace-Data', op: 'exists' }],
      carrier: { type: 'header', field_name: 'X-Trace-Data' },
      encoding: 'base64url',
    },
    response: {
      status_code: 200,
      content_type: 'text/plain; charset=utf-8',
      carrier: { type: 'header', field_name: 'X-Trace-Ack' },
      encoding: 'base64url',
    },
  },
  {
    id: 'nnep-ws-channel-v1',
    name: 'WebSocket Realtime Channel',
    protocol: 'ws',
    builtin: true,
    hash: 'h6',
    request: {
      method: 'POST',
      content_type: 'application/octet-stream',
      match: [{ location: 'header', name: 'X-WS-Channel', op: 'exact', value: 'live' }],
      headers: { 'X-WS-Channel': 'live', 'X-Request-Id': '{{uuid}}' },
      query_params: { nonce: '{{rand_hex:12-24}}' },
      carrier: { type: 'raw_body' },
      encoding: 'raw',
    },
    response: {
      status_code: 200,
      content_type: 'application/octet-stream',
      carrier: { type: 'raw_body' },
      encoding: 'raw',
    },
  },
];

function fixtureById(id: string): TrafficProfile {
  const found = BUILTIN_FIXTURES.find((item) => item.id === id);
  assert.ok(found, `fixture ${id} not found`);
  return found;
}

test('round-trips builtin traffic profiles with random placeholders through raw HTTP format and parse', () => {
  for (const fixture of BUILTIN_FIXTURES) {
    const rawReq = formatRawHttpRequest(fixture);
    if (fixture.id === 'nnep-get-header-v1') {
      assert.ok(rawReq.includes('_={{rand_hex:8-16}}'), rawReq);
    }
    if (fixture.id === 'nnep-form-submit-v1') {
      assert.ok(rawReq.includes('nonce={{rand_hex:12-24}}'), rawReq);
    }
    const parsedReq = parseRawHttpRequestToProfile(rawReq, fixture);
    assert.equal(parsedReq.ok, true, `${fixture.id} req parse failed`);
    if (parsedReq.ok) {
      assert.equal(parsedReq.profile.request.method, fixture.request.method, fixture.id);
      assert.equal(
        parsedReq.profile.request.carrier.type,
        fixture.request.carrier.type,
        fixture.id
      );
      assert.equal(
        parsedReq.profile.request.carrier.field_name,
        fixture.request.carrier.field_name,
        fixture.id
      );
      if (fixture.request.carrier.type === 'template') {
        assert.equal(
          parsedReq.profile.request.carrier.template,
          fixture.request.carrier.template,
          fixture.id
        );
      }
      assert.deepEqual(parsedReq.profile.request.headers, fixture.request.headers, fixture.id);
      assert.deepEqual(parsedReq.profile.request.match, fixture.request.match, fixture.id);
    }

    const rawResp = formatRawHttpResponse(fixture);
    const parsedResp = parseRawHttpResponseToProfile(rawResp, fixture);
    assert.equal(parsedResp.ok, true, `${fixture.id} resp parse failed`);
    if (parsedResp.ok) {
      assert.equal(
        parsedResp.profile.response.status_code,
        fixture.response.status_code,
        fixture.id
      );
      assert.equal(
        parsedResp.profile.response.carrier.type,
        fixture.response.carrier.type,
        fixture.id
      );
      assert.equal(
        parsedResp.profile.response.carrier.field_name,
        fixture.response.carrier.field_name,
        fixture.id
      );
      if (fixture.response.carrier.type === 'template') {
        assert.equal(
          parsedResp.profile.response.carrier.template,
          fixture.response.carrier.template,
          fixture.id
        );
      }
    }
  }
});

test('syncs gate header match rule, derives template anchors, and switches carriers when editing raw HTTP', () => {
  const jsonProfile = fixtureById('nnep-json-api-v1');
  const editedReq = [
    'POST /api/v2/sync HTTP/1.1',
    'Host: target.example',
    'Content-Type: application/json',
    'X-Api-Channel: burp-custom-v1',
    '',
    '{"burp_req":"{{payload}}"}',
  ].join('\n');
  const reqRes = parseRawHttpRequestToProfile(editedReq, jsonProfile);
  assert.equal(reqRes.ok, true);
  if (reqRes.ok) {
    assert.equal(reqRes.profile.request.headers?.['X-Api-Channel'], 'burp-custom-v1');
    assert.equal(reqRes.profile.request.match?.[0].value, 'burp-custom-v1');
    assert.equal(reqRes.profile.request.carrier.left_anchor, '{"burp_req":"');
    assert.equal(reqRes.profile.request.carrier.right_anchor, '"}');
  }

  const editedResp = [
    'HTTP/1.1 201 Created',
    'Content-Type: application/json',
    'X-Custom-Ack: yes',
    '',
    '{"burp_resp":"{{payload}}"}',
  ].join('\n');
  const respRes = parseRawHttpResponseToProfile(editedResp, jsonProfile);
  assert.equal(respRes.ok, true);
  if (respRes.ok) {
    assert.equal(respRes.profile.response.status_code, 201);
    assert.equal(respRes.profile.response.headers?.['X-Custom-Ack'], 'yes');
    assert.equal(respRes.profile.response.carrier.left_anchor, '{"burp_resp":"');
    assert.equal(respRes.profile.response.carrier.right_anchor, '"}');
  }

  const querySwitched = parseRawHttpRequestToProfile(
    'GET /probe?sig={{payload}} HTTP/1.1\nHost: target.example\n\n',
    fixtureById('nnep-get-header-v1')
  );
  assert.equal(querySwitched.ok, true);
  if (querySwitched.ok) {
    assert.equal(querySwitched.profile.request.carrier.type, 'query');
    assert.equal(querySwitched.profile.request.carrier.field_name, 'sig');
    assert.equal(querySwitched.profile.request.match?.[0].location, 'query');
    assert.equal(querySwitched.profile.request.match?.[0].name, 'sig');
  }

  const missingPayload = parseRawHttpRequestToProfile(
    'POST / HTTP/1.1\nHost: target.example\n\n{"data":"static"}',
    jsonProfile
  );
  assert.deepEqual(missingPayload, { ok: false, error: 'missing_payload' });

  const dupPayload = parseRawHttpResponseToProfile(
    'HTTP/1.1 200 OK\nX-A: {{payload}}\n\n{{payload}}',
    jsonProfile
  );
  assert.deepEqual(dupPayload, { ok: false, error: 'multiple_payloads' });
});

test('persists edited request path, prunes stale carrier exists rules, rejects partial field payloads, and preserves custom anchors', () => {
  // 1. Path edit on a profile with no initial match rules creates a path match rule and resets when reverted to /
  const rawProfile = fixtureById('nnep-http-raw-v1');
  const withCustomPath = parseRawHttpRequestToProfile(
    'POST /api/v2/upload HTTP/1.1\nHost: target.example\nContent-Type: application/octet-stream\n\n{{payload}}',
    rawProfile
  );
  assert.equal(withCustomPath.ok, true);
  if (withCustomPath.ok) {
    assert.deepEqual(withCustomPath.profile.request.match, [
      { location: 'path', name: '', op: 'exact', value: '/api/v2/upload' },
    ]);
    assert.match(
      formatRawHttpRequest(withCustomPath.profile),
      /^POST \/api\/v2\/upload HTTP\/1\.1/
    );
    const revertedPath = parseRawHttpRequestToProfile(
      'POST / HTTP/1.1\nHost: target.example\nContent-Type: application/octet-stream\n\n{{payload}}',
      withCustomPath.profile
    );
    assert.equal(revertedPath.ok, true);
    if (revertedPath.ok) {
      assert.equal(revertedPath.profile.request.match, undefined);
    }
  }

  // 2. Switching GET header carrier to POST body template prunes stale X-Trace-Data exists rule
  const headerProbe = fixtureById('nnep-get-header-v1');
  const bodySwitched = parseRawHttpRequestToProfile(
    'POST / HTTP/1.1\nHost: target.example\nContent-Type: application/json\n\n{"p":"{{payload}}"}',
    headerProbe
  );
  assert.equal(bodySwitched.ok, true);
  if (bodySwitched.ok) {
    assert.equal(bodySwitched.profile.request.carrier.type, 'template');
    assert.equal(
      (bodySwitched.profile.request.match || []).some((r) => r.name === 'X-Trace-Data'),
      false
    );
  }

  // 3. Header/Cookie/Query/Form carriers reject prefix/suffix around {{payload}}
  const partialHeader = parseRawHttpRequestToProfile(
    'GET / HTTP/1.1\nHost: target.example\nAuthorization: Bearer {{payload}}\n\n',
    headerProbe
  );
  assert.deepEqual(partialHeader, { ok: false, error: 'partial_field_payload' });

  // 4. Custom template anchors survive header/status edits when body template stays compatible
  const jsonBase = fixtureById('nnep-json-api-v1');
  const customAnchorBase: TrafficProfile = {
    ...jsonBase,
    request: {
      ...jsonBase.request,
      carrier: {
        type: 'template',
        template: '{"outer":{"inner":"{{payload}}"}}',
        left_anchor: '"inner":"',
        right_anchor: '"',
      },
    },
  };
  const headerOnlyEdit = parseRawHttpRequestToProfile(
    'POST / HTTP/1.1\nHost: target.example\nContent-Type: application/json\nX-Api-Channel: next\n\n{"outer":{"inner":"{{payload}}"}}',
    customAnchorBase
  );
  assert.equal(headerOnlyEdit.ok, true);
  if (headerOnlyEdit.ok) {
    assert.equal(headerOnlyEdit.profile.request.carrier.left_anchor, '"inner":"');
    assert.equal(headerOnlyEdit.profile.request.carrier.right_anchor, '"');
  }

  // 5. Multipart boundary parses cleanly when part body contains -- lines and omits filename
  const mpRes = parseRawHttpRequestToProfile(
    [
      'POST / HTTP/1.1',
      'Host: target.example',
      'Content-Type: multipart/form-data; boundary=CustomBound123',
      'X-Upload-Mode: chunk',
      '',
      '--CustomBound123',
      'Content-Disposition: form-data; name="note"',
      '',
      '-----BEGIN NOTE-----\nhello\n-----END NOTE-----',
      '--CustomBound123',
      'Content-Disposition: form-data; name="chunk"',
      'Content-Type: application/octet-stream',
      '',
      '{{payload}}',
      '--CustomBound123--',
    ].join('\n'),
    fixtureById('nnep-multipart-upload-v1')
  );
  assert.equal(mpRes.ok, true);
  if (mpRes.ok) {
    assert.equal(mpRes.profile.request.carrier.type, 'multipart_field');
    assert.equal(mpRes.profile.request.carrier.field_name, 'chunk');
    assert.equal(mpRes.profile.request.carrier.file_name, undefined);
    assert.equal(
      mpRes.profile.request.carrier.extra_fields?.note,
      '-----BEGIN NOTE-----\nhello\n-----END NOTE-----'
    );
  }
});

test('formatRawHttpRequest reflects header, query, and cookie match rules even when request.headers omits them', () => {
  const importedProfile: TrafficProfile = {
    id: 'custom-imported',
    name: 'Custom Imported',
    builtin: false,
    hash: '',
    request: {
      method: 'POST',
      content_type: 'application/json',
      match: [
        { location: 'header', name: 'X-Nodejs-Qa', op: 'exact', value: '1' },
        { location: 'query', name: 'channel', op: 'exact', value: 'sync' },
        { location: 'cookie', name: 'gate_ck', op: 'exact', value: 'ok' },
      ],
      carrier: { type: 'template', template: '{"payload":"{{payload}}"}' },
      encoding: 'base64url',
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: { type: 'template', template: '{"result":"{{payload}}"}' },
      encoding: 'base64url',
    },
  };

  const formatted = formatRawHttpRequest(importedProfile);
  assert.match(formatted, /^POST \/\?channel=sync HTTP\/1\.1/);
  assert.match(formatted, /^X-Nodejs-Qa: 1$/m);
  assert.match(formatted, /^Cookie: gate_ck=ok$/m);
});
