import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatRawHttpRequest,
  formatRawHttpResponse,
  parseRawHttpRequestToProfile,
  parseRawHttpResponseToProfile,
} from './trafficHttpCodec.ts';
import { isBodyCarrier, isEncodingAllowedForCarrier, TRAFFIC_ENCODINGS } from './trafficProfile.ts';
import type {
  TrafficCarrier,
  TrafficCarrierType,
  TrafficEncoding,
  TrafficMatchRule,
  TrafficProfile,
  TrafficRequestSpec,
} from '../../types.ts';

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

interface DeterministicRng {
  nextFloat: () => number;
  int: (min: number, maxInclusive: number) => number;
  bool: (trueProb?: number) => boolean;
  pick: <T>(items: readonly T[]) => T;
  token: (alphabet: string, minLen: number, maxLen: number) => string;
}

function createMulberry32(seed: number): DeterministicRng {
  let state = seed >>> 0;
  const nextFloat = (): number => {
    state = (state + 0x6d2b79f5) >>> 0;
    let z = state;
    z = Math.imul(z ^ (z >>> 15), z | 1);
    z ^= z + Math.imul(z ^ (z >>> 7), z | 61);
    return ((z ^ (z >>> 14)) >>> 0) / 4294967296;
  };
  const int = (min: number, maxInclusive: number): number =>
    min + Math.floor(nextFloat() * (maxInclusive - min + 1));
  const bool = (trueProb = 0.5): boolean => nextFloat() < trueProb;
  const pick = <T>(items: readonly T[]): T => items[int(0, items.length - 1)];
  const token = (alphabet: string, minLen: number, maxLen: number): string => {
    const len = int(minLen, maxLen);
    let out = '';
    for (let i = 0; i < len; i += 1) {
      out += alphabet[int(0, alphabet.length - 1)];
    }
    return out;
  };
  return { nextFloat, int, bool, pick, token };
}

const IDENT_ALPHABET = 'abcdefghijklmnopqrstuvwxyz0123456789_';
const VALUE_ALPHABET = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~:@/$%';
const HTTP_REQ_CARRIERS: readonly TrafficCarrierType[] = [
  'raw_body',
  'template',
  'form_field',
  'multipart_field',
  'header',
  'cookie',
  'query',
];
const HTTP_RESP_CARRIERS: readonly TrafficCarrierType[] = [
  'raw_body',
  'template',
  'header',
  'cookie',
];
const TEMPLATE_FACTORIES: ReadonlyArray<(tag: string) => string> = [
  (tag) => `{"tag":"${tag}","nonce":"{{rand_hex:8-16}}","data":"{{payload}}"}`,
  (tag) => `{"meta":{"ts":"{{timestamp_ms}}","id":"{{uuid}}"},"envelope":{"${tag}":"{{payload}}"}}`,
  (tag) => `<envelope id="{{uuid}}" tag="${tag}"><blob>{{payload}}</blob></envelope>`,
  (tag) => `prefix_${tag}={{rand_hex:12-24}}&frame={{payload}}&end=1`,
];

function allowedEncodingsFor(carrier: TrafficCarrierType): TrafficEncoding[] {
  return TRAFFIC_ENCODINGS.filter((enc) => isEncodingAllowedForCarrier(carrier, enc));
}

function generateTrafficProfile(rng: DeterministicRng, idx: number): TrafficProfile {
  const isWS = idx % 8 === 7;
  const protocol = isWS ? 'ws' : 'http';
  const reqCarrierType: TrafficCarrierType = isWS
    ? idx % 16 === 7
      ? 'raw_body'
      : 'template'
    : HTTP_REQ_CARRIERS[idx % HTTP_REQ_CARRIERS.length];

  const method: TrafficRequestSpec['method'] = isWS
    ? 'POST'
    : isBodyCarrier(reqCarrierType)
      ? rng.pick(['POST', 'PUT', 'PATCH'] as const)
      : rng.pick(['GET', 'POST', 'PUT', 'PATCH'] as const);

  const reqEncoding = rng.pick(allowedEncodingsFor(reqCarrierType));
  const headers: Record<string, string> = {};
  const headerPool = ['X-Api-Channel', 'X-Request-Id', 'X-Correlation', 'X-Tenant', 'User-Agent'];
  const headerCount = rng.int(0, 3);
  for (let i = 0; i < headerCount; i += 1) {
    const name = headerPool[i];
    headers[name] = rng.bool(0.35)
      ? rng.pick(['{{uuid}}', '{{rand_hex:12-24}}', '{{timestamp_ms}}'])
      : `val-${rng.token(VALUE_ALPHABET, 3, 12)}`;
  }

  const cookies: Record<string, string> = {};
  const cookieCount = rng.int(0, 2);
  for (let i = 0; i < cookieCount; i += 1) {
    cookies[`ck_${i}_${rng.token(IDENT_ALPHABET, 2, 5)}`] = rng.token(
      'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-:.',
      3,
      12
    );
  }

  const queryParams: Record<string, string> = {};
  const queryCount = rng.int(0, 2);
  for (let i = 0; i < queryCount; i += 1) {
    queryParams[`qp_${i}_${rng.token(IDENT_ALPHABET, 2, 5)}`] = rng.bool(0.3)
      ? '{{rand_hex:8-16}}'
      : rng.token('abcdefghijklmnopqrstuvwxyz0123456789 -_:/@', 2, 10);
  }

  let reqContentType: string | undefined;
  let reqCarrier: TrafficCarrier;
  switch (reqCarrierType) {
    case 'raw_body':
      reqContentType = rng.pick(['application/octet-stream', 'application/x-protobuf']);
      reqCarrier = { type: 'raw_body' };
      break;
    case 'template': {
      reqContentType = isWS
        ? 'application/octet-stream'
        : rng.pick(['application/json', 'application/xml', 'text/plain; charset=utf-8']);
      const tpl = rng.pick(TEMPLATE_FACTORIES)(`req_${rng.token(IDENT_ALPHABET, 2, 6)}`);
      reqCarrier = { type: 'template', template: tpl };
      break;
    }
    case 'form_field': {
      reqContentType = rng.pick([
        'application/x-www-form-urlencoded',
        'application/x-www-form-urlencoded; charset=utf-8',
      ]);
      const fieldName = `f_${rng.token(IDENT_ALPHABET, 2, 6)}`;
      const extra: Record<string, string> = {};
      const extraCount = rng.int(0, 2);
      for (let i = 0; i < extraCount; i += 1) {
        extra[`ef_${i}`] = rng.bool(0.4)
          ? '{{timestamp_ms}}'
          : `v ${rng.token(IDENT_ALPHABET, 2, 6)}`;
      }
      reqCarrier = {
        type: 'form_field',
        field_name: fieldName,
        ...(Object.keys(extra).length > 0 ? { extra_fields: extra } : {}),
      };
      break;
    }
    case 'multipart_field': {
      reqContentType = rng.bool(0.5)
        ? 'multipart/form-data'
        : `multipart/form-data; boundary=Bound_${rng.token(IDENT_ALPHABET, 4, 8)}`;
      const fieldName = `mp_${rng.token(IDENT_ALPHABET, 2, 6)}`;
      const extra: Record<string, string> = {};
      if (rng.bool(0.6)) {
        extra.meta = rng.bool(0.5) ? '{{rand_hex:12-24}}' : `note-${idx}`;
      }
      reqCarrier = {
        type: 'multipart_field',
        field_name: fieldName,
        file_name: `${rng.token(IDENT_ALPHABET, 3, 6)}.bin`,
        part_content_type: rng.pick(['application/octet-stream', 'image/png']),
        ...(Object.keys(extra).length > 0 ? { extra_fields: extra } : {}),
      };
      break;
    }
    case 'header':
      reqContentType = method === 'GET' ? undefined : rng.pick([undefined, 'application/json']);
      reqCarrier = { type: 'header', field_name: `X-Carrier-${rng.token(IDENT_ALPHABET, 3, 7)}` };
      break;
    case 'cookie':
      reqContentType = undefined;
      reqCarrier = { type: 'cookie', field_name: `nn_c_${rng.token(IDENT_ALPHABET, 3, 7)}` };
      break;
    case 'query':
      reqContentType = undefined;
      reqCarrier = { type: 'query', field_name: `nn_q_${rng.token(IDENT_ALPHABET, 3, 7)}` };
      break;
  }

  const match: TrafficMatchRule[] = [];
  const defaultPath = isWS ? '/ws' : '/';
  const customPath = rng.bool(0.55)
    ? `${isWS ? '/ws' : '/api'}/${rng.token(IDENT_ALPHABET, 2, 6)}`
    : defaultPath;
  if (customPath !== defaultPath) {
    match.push({ location: 'path', name: '', op: 'exact', value: customPath });
  }
  const firstHeader = Object.entries(headers)[0];
  if (firstHeader && !firstHeader[1].includes('{{') && rng.bool(0.5)) {
    match.push({ location: 'header', name: firstHeader[0], op: 'exact', value: firstHeader[1] });
  }
  const firstCookie = Object.entries(cookies)[0];
  if (firstCookie && rng.bool(0.4)) {
    match.push({ location: 'cookie', name: firstCookie[0], op: 'exact', value: firstCookie[1] });
  }
  if (
    (reqCarrier.type === 'header' || reqCarrier.type === 'cookie' || reqCarrier.type === 'query') &&
    reqCarrier.field_name &&
    rng.bool(0.5)
  ) {
    match.push({ location: reqCarrier.type, name: reqCarrier.field_name, op: 'exists' });
  }

  const respCarrierType: TrafficCarrierType = isWS
    ? rng.pick(['raw_body', 'template'] as const)
    : HTTP_RESP_CARRIERS[Math.floor(idx / 2) % HTTP_RESP_CARRIERS.length];
  const respEncoding = rng.pick(allowedEncodingsFor(respCarrierType));
  let respCarrier: TrafficCarrier;
  switch (respCarrierType) {
    case 'raw_body':
      respCarrier = { type: 'raw_body' };
      break;
    case 'template':
      respCarrier = {
        type: 'template',
        template: rng.pick(TEMPLATE_FACTORIES)(`resp_${rng.token(IDENT_ALPHABET, 2, 6)}`),
      };
      break;
    case 'header':
      respCarrier = { type: 'header', field_name: `X-Ack-${rng.token(IDENT_ALPHABET, 3, 7)}` };
      break;
    case 'cookie':
      respCarrier = { type: 'cookie', field_name: `nn_r_${rng.token(IDENT_ALPHABET, 3, 7)}` };
      break;
    default:
      respCarrier = { type: 'raw_body' };
  }

  const respHeaders: Record<string, string> = {};
  if (!isWS) {
    const respHeaderCount = rng.int(0, 2);
    const respPool = ['X-Edge-Node', 'X-Trace-Reply', 'Cache-Control'];
    for (let i = 0; i < respHeaderCount; i += 1) {
      const name = respPool[i];
      respHeaders[name] =
        name === 'Cache-Control' ? 'private, max-age=0' : `r-${rng.token(VALUE_ALPHABET, 3, 10)}`;
    }
  }

  return {
    id: `prop-profile-${idx}`,
    name: `Generated Profile ${idx}`,
    protocol,
    builtin: false,
    hash: `h-${idx}`,
    request: {
      method,
      content_type: reqContentType,
      match: match.length > 0 ? match : undefined,
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      cookies: Object.keys(cookies).length > 0 ? cookies : undefined,
      query_params: Object.keys(queryParams).length > 0 ? queryParams : undefined,
      carrier: reqCarrier,
      encoding: reqEncoding,
    },
    response: {
      status_code: isWS ? 200 : rng.pick([200, 201, 202, 204]),
      content_type: isWS
        ? 'application/octet-stream'
        : rng.pick(['application/json', 'application/octet-stream', 'text/plain; charset=utf-8']),
      headers: Object.keys(respHeaders).length > 0 ? respHeaders : undefined,
      carrier: respCarrier,
      encoding: respEncoding,
    },
  };
}

test('property: 240 generated traffic profiles round-trip deterministically through raw HTTP request and response codecs', () => {
  const rng = createMulberry32(0x20261202);
  const sampleCount = 240;

  for (let i = 0; i < sampleCount; i += 1) {
    const profile = generateTrafficProfile(rng, i);

    const rawReq = formatRawHttpRequest(profile);
    const parsedReq = parseRawHttpRequestToProfile(rawReq, profile);
    assert.equal(parsedReq.ok, true, `case ${i} request parse failed:\n${rawReq}`);
    if (!parsedReq.ok) continue;

    assert.equal(parsedReq.profile.protocol, profile.protocol, `case ${i} protocol`);
    assert.equal(parsedReq.profile.request.method, profile.request.method, `case ${i} method`);
    assert.equal(
      parsedReq.profile.request.encoding,
      profile.request.encoding,
      `case ${i} req encoding`
    );
    assert.equal(
      parsedReq.profile.request.carrier.type,
      profile.request.carrier.type,
      `case ${i} req carrier.type`
    );
    assert.equal(
      parsedReq.profile.request.carrier.field_name,
      profile.request.carrier.field_name,
      `case ${i} req field_name`
    );
    if (profile.request.carrier.type === 'template') {
      assert.equal(
        parsedReq.profile.request.carrier.template,
        profile.request.carrier.template,
        `case ${i} req template`
      );
      assert.equal(typeof parsedReq.profile.request.carrier.left_anchor, 'string');
      assert.equal(typeof parsedReq.profile.request.carrier.right_anchor, 'string');
    }
    if (
      profile.request.carrier.type === 'form_field' ||
      profile.request.carrier.type === 'multipart_field'
    ) {
      assert.deepEqual(
        parsedReq.profile.request.carrier.extra_fields,
        profile.request.carrier.extra_fields,
        `case ${i} req extra_fields`
      );
    }
    if (profile.request.carrier.type === 'multipart_field') {
      assert.equal(
        parsedReq.profile.request.carrier.file_name,
        profile.request.carrier.file_name,
        `case ${i} req file_name`
      );
      assert.equal(
        parsedReq.profile.request.carrier.part_content_type,
        profile.request.carrier.part_content_type,
        `case ${i} req part_content_type`
      );
    }
    assert.deepEqual(
      parsedReq.profile.request.headers,
      profile.request.headers,
      `case ${i} req headers`
    );
    assert.deepEqual(
      parsedReq.profile.request.cookies,
      profile.request.cookies,
      `case ${i} req cookies`
    );
    assert.deepEqual(
      parsedReq.profile.request.query_params,
      profile.request.query_params,
      `case ${i} req query_params`
    );
    assert.deepEqual(
      parsedReq.profile.request.match ?? [],
      profile.request.match ?? [],
      `case ${i} req match`
    );

    const reformattedReq = formatRawHttpRequest(parsedReq.profile);
    assert.equal(reformattedReq, rawReq, `case ${i} request format idempotence`);
    const reparsedReq = parseRawHttpRequestToProfile(reformattedReq, parsedReq.profile);
    assert.equal(reparsedReq.ok, true, `case ${i} request second parse`);
    if (reparsedReq.ok) {
      assert.deepEqual(
        reparsedReq.profile.request,
        parsedReq.profile.request,
        `case ${i} req fixed point`
      );
    }

    const rawResp = formatRawHttpResponse(profile);
    const parsedResp = parseRawHttpResponseToProfile(rawResp, profile);
    assert.equal(parsedResp.ok, true, `case ${i} response parse failed:\n${rawResp}`);
    if (!parsedResp.ok) continue;

    assert.equal(
      parsedResp.profile.response.status_code,
      profile.response.status_code,
      `case ${i} resp status_code`
    );
    assert.equal(
      parsedResp.profile.response.encoding,
      profile.response.encoding,
      `case ${i} resp encoding`
    );
    assert.equal(
      parsedResp.profile.response.carrier.type,
      profile.response.carrier.type,
      `case ${i} resp carrier.type`
    );
    assert.equal(
      parsedResp.profile.response.carrier.field_name,
      profile.response.carrier.field_name,
      `case ${i} resp field_name`
    );
    if (profile.response.carrier.type === 'template') {
      assert.equal(
        parsedResp.profile.response.carrier.template,
        profile.response.carrier.template,
        `case ${i} resp template`
      );
    }
    assert.deepEqual(
      parsedResp.profile.response.headers,
      profile.response.headers,
      `case ${i} resp headers`
    );

    const reformattedResp = formatRawHttpResponse(parsedResp.profile);
    assert.equal(reformattedResp, rawResp, `case ${i} response format idempotence`);
    const reparsedResp = parseRawHttpResponseToProfile(reformattedResp, parsedResp.profile);
    assert.equal(reparsedResp.ok, true, `case ${i} response second parse`);
    if (reparsedResp.ok) {
      assert.deepEqual(
        reparsedResp.profile.response,
        parsedResp.profile.response,
        `case ${i} resp fixed point`
      );
    }
  }
});
