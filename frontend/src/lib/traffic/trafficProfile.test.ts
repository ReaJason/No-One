import assert from 'node:assert/strict';
import test from 'node:test';

import {
  BUILTIN_TRAFFIC_PROFILE_DESC_KEYS,
  allowedCustomizerRequestEncodings,
  allowedCustomizerResponseEncodings,
  cloneTrafficProfile,
  createBlankTrafficProfile,
  effectiveTrafficProtocol,
  estimateMaxEncodedBytes,
  filterGeneratorTrafficProfiles,
  formatTrafficByteLimit,
  hasTrafficProfileDrift,
  isDubboEndpointUrl,
  isEncodingAllowedForCarrier,
  isNativeWebSocketSite,
  isNonBodyResponseCarrier,
  isRawWebSocketComponent,
  isRequestCarrierAllowed,
  isRuntimeWebSocketSupported,
  isSiteNonBodyResponseCarrier,
  isSoapTrafficProfileCompatible,
  isTrafficProfileCompatibleWithProtocol,
  isWebSocketEndpointUrl,
  parseTrafficProfileJSON,
  resolveCustomizerRequestLocation,
  resolveCustomizerResponseLocation,
  sanitizeTrafficProfile,
  suggestCloneName,
  trafficProtocolForEndpoint,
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

test('site request and response non-body carriers remain independent', () => {
  const profile = createBlankTrafficProfile('Carrier Matrix');
  profile.request.carrier = { type: 'header', field_name: 'X-NNEP-Request' };
  profile.response.carrier = { type: 'raw_body' };

  assert.equal(isNonBodyResponseCarrier('header'), true);
  assert.equal(isNonBodyResponseCarrier('cookie'), true);
  assert.equal(isNonBodyResponseCarrier('query'), false);
  assert.equal(isNonBodyResponseCarrier('raw_body'), false);
  assert.equal(isSiteNonBodyResponseCarrier({ traffic_profile: profile }), false);

  profile.response.carrier = { type: 'cookie', field_name: 'nnep-response' };
  assert.equal(isSiteNonBodyResponseCarrier({ traffic_profile: profile }), true);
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

test('dubbo traffic profile helpers select native TCP protocol and header-only gates', () => {
  assert.equal(isDubboEndpointUrl('dubbo://127.0.0.1:20880'), true);
  assert.equal(isDubboEndpointUrl('DUBBO://example.local:20880/'), true);
  assert.equal(isDubboEndpointUrl('http://127.0.0.1:20880'), false);
  assert.equal(trafficProtocolForEndpoint('dubbo://127.0.0.1:20880'), 'dubbo');
  assert.equal(trafficProtocolForEndpoint('ws://127.0.0.1:8080/ws'), 'ws');
  assert.equal(trafficProtocolForEndpoint('http://127.0.0.1:8080/api', true), 'ws');
  assert.equal(trafficProtocolForEndpoint('http://127.0.0.1:8080/api'), 'http');

  const profile = createBlankTrafficProfile('Dubbo Bridge', '', 'dubbo');
  assert.equal(effectiveTrafficProtocol(profile), 'dubbo');
  assert.equal(isTrafficProfileCompatibleWithProtocol(profile, 'dubbo'), true);
  assert.equal(isTrafficProfileCompatibleWithProtocol(profile, 'http'), false);
  assert.equal(profile.request.carrier.type, 'raw_body');
  assert.deepEqual(profile.request.match, [
    { location: 'header', name: 'X-Dubbo-Channel', op: 'exact', value: 'nnep' },
  ]);

  const sanitized = sanitizeTrafficProfile({
    ...profile,
    request: {
      ...profile.request,
      match: [
        ...(profile.request.match || []),
        { location: 'query', name: 'channel', op: 'exact', value: 'ignored' },
        { location: 'content_type', name: '', op: 'contains', value: 'json' },
      ],
    },
  });
  assert.deepEqual(
    sanitized.request.match?.map((rule) => rule.location),
    ['header']
  );
  assert.equal(effectiveTrafficProtocol(sanitized), 'dubbo');
});

const SOAP_REQUEST_TEMPLATE =
  '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><Execute xmlns="urn:test"><payload>{{payload}}</payload></Execute></soap:Body></soap:Envelope>';
const SOAP_RESPONSE_TEMPLATE =
  '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><ExecuteResponse xmlns="urn:test"><payload>{{payload}}</payload></ExecuteResponse></soap:Body></soap:Envelope>';

function soapProfile() {
  const profile = createBlankTrafficProfile('SOAP Test');
  profile.request.method = 'POST';
  profile.request.content_type = 'text/xml; charset=utf-8';
  profile.request.match = [
    {
      location: 'header',
      name: 'SOAPAction',
      op: 'exact',
      value: '"urn:test:Execute"',
    },
  ];
  profile.request.carrier = { type: 'template', template: SOAP_REQUEST_TEMPLATE };
  profile.request.encoding = 'base64url';
  profile.response.content_type = 'text/xml; charset=utf-8';
  profile.response.carrier = { type: 'template', template: SOAP_RESPONSE_TEMPLATE };
  profile.response.encoding = 'base64url';
  return profile;
}

test('soap traffic profile compatibility covers SOAP envelopes, gates, and content types', () => {
  const base = soapProfile();
  assert.equal(isSoapTrafficProfileCompatible(base), true);

  for (const contentType of [
    'text/xml',
    'application/xml; charset=utf-8',
    'application/soap+xml',
    'application/vnd.example+xml',
  ]) {
    const profile = soapProfile();
    profile.request.content_type = contentType;
    assert.equal(isSoapTrafficProfileCompatible(profile), true, contentType);
  }

  for (const location of ['header', 'query', 'cookie', 'path'] as const) {
    const profile = soapProfile();
    profile.request.match = [{ location, name: 'channel', op: 'exact', value: 'soap' }];
    assert.equal(isSoapTrafficProfileCompatible(profile), true, location);
  }

  for (const namespace of [
    'http://schemas.xmlsoap.org/soap/envelope/',
    'http://www.w3.org/2003/05/soap-envelope',
  ]) {
    const profile = soapProfile();
    profile.request.carrier.template = SOAP_REQUEST_TEMPLATE.replace(
      'http://schemas.xmlsoap.org/soap/envelope/',
      namespace
    );
    profile.response.carrier.template = SOAP_RESPONSE_TEMPLATE.replace(
      'http://schemas.xmlsoap.org/soap/envelope/',
      namespace
    );
    assert.equal(isSoapTrafficProfileCompatible(profile), true, namespace);
  }

  const placeholderProfile = soapProfile();
  placeholderProfile.request.carrier.template =
    '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Header><trace>{{timestamp}}</trace><id>{{uuid}}</id></soap:Header><soap:Body><payload>{{payload}}</payload></soap:Body></soap:Envelope>';
  assert.equal(isSoapTrafficProfileCompatible(placeholderProfile), true);

  const escapedProfile = soapProfile();
  escapedProfile.request.carrier.template =
    '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><note title="a &amp; b &#x1F600;">x &lt; y &gt; z &apos;q&apos; &quot;r&quot;</note>{{payload}}</soap:Body></soap:Envelope>';
  assert.equal(isSoapTrafficProfileCompatible(escapedProfile), true);
});

test('soap traffic profile compatibility rejects non-SOAP structures and invalid XML', () => {
  const cases: Array<[string, (profile: ReturnType<typeof soapProfile>) => void]> = [
    [
      'content_type gate only',
      (p) =>
        (p.request.match = [{ location: 'content_type', name: '', op: 'contains', value: 'xml' }]),
    ],
    ['missing gates', (p) => (p.request.match = [])],
    ['non-POST method', (p) => (p.request.method = 'PUT')],
    ['JSON content type', (p) => (p.request.content_type = 'application/json')],
    ['ws protocol', (p) => (p.protocol = 'ws')],
    ['raw request carrier', (p) => (p.request.carrier = { type: 'raw_body' })],
    ['raw response carrier', (p) => (p.response.carrier = { type: 'raw_body' })],
    [
      'wrong root namespace',
      (p) =>
        (p.request.carrier.template =
          '<Envelope xmlns="urn:not-soap"><Body>{{payload}}</Body></Envelope>'),
    ],
    [
      'malformed XML',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>{{payload}}</soap:Body>'),
    ],
    [
      'missing body',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Header>{{payload}}</soap:Header></soap:Envelope>'),
    ],
    [
      'body nested in header',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Header><soap:Body>{{payload}}</soap:Body></soap:Header></soap:Envelope>'),
    ],
    ['top-level text', (p) => (p.request.carrier.template = `text${SOAP_REQUEST_TEMPLATE}`)],
    [
      'unknown text entity',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><x>&bogus;</x>{{payload}}</soap:Body></soap:Envelope>'),
    ],
    [
      'raw ampersand in text',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><x>a & b</x>{{payload}}</soap:Body></soap:Envelope>'),
    ],
    [
      'invalid numeric reference',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><x>&#x110000;</x>{{payload}}</soap:Body></soap:Envelope>'),
    ],
    [
      'unknown attribute entity',
      (p) =>
        (p.request.carrier.template =
          '<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><x a="&bogus;">{{payload}}</x></soap:Body></soap:Envelope>'),
    ],
    [
      'unclosed placeholder',
      (p) => (p.request.carrier.template = `${SOAP_REQUEST_TEMPLATE}{{payload`),
    ],
  ];

  for (const [name, mutate] of cases) {
    const profile = soapProfile();
    mutate(profile);
    assert.equal(isSoapTrafficProfileCompatible(profile), false, name);
  }
});

test('customizer location helpers reflect template and body carriers and filter encodings', () => {
  assert.equal(resolveCustomizerRequestLocation('raw_body'), 'body');
  assert.equal(resolveCustomizerRequestLocation('template'), 'body');
  assert.equal(resolveCustomizerRequestLocation('form_field'), 'body');
  assert.equal(resolveCustomizerRequestLocation('multipart_field'), 'body');
  assert.equal(resolveCustomizerRequestLocation('query'), 'query');
  assert.equal(resolveCustomizerRequestLocation('header'), 'header');
  assert.equal(resolveCustomizerRequestLocation('cookie'), null);

  assert.equal(resolveCustomizerResponseLocation('raw_body'), 'body');
  assert.equal(resolveCustomizerResponseLocation('template'), 'body');
  assert.equal(resolveCustomizerResponseLocation('header'), 'header');
  assert.equal(resolveCustomizerResponseLocation('cookie'), null);

  assert.deepEqual(allowedCustomizerRequestEncodings('body', 'template'), [
    'base64',
    'base64url',
    'hex',
  ]);
  assert.deepEqual(allowedCustomizerRequestEncodings('body', 'raw_body'), [
    'raw',
    'base64',
    'base64url',
    'hex',
  ]);
  assert.deepEqual(allowedCustomizerResponseEncodings('body', 'template'), [
    'base64',
    'base64url',
    'hex',
  ]);
});

test('filterGeneratorTrafficProfiles blocks ws on PHP/ASP and dubbo outside Java Dubbo', () => {
  assert.equal(isRuntimeWebSocketSupported('php'), false);
  assert.equal(isRuntimeWebSocketSupported('asp'), false);
  assert.equal(isRuntimeWebSocketSupported('java'), true);
  assert.equal(isRuntimeWebSocketSupported('dotnet'), true);
  assert.equal(isRuntimeWebSocketSupported('nodejs'), true);

  const httpP = { ...createBlankTrafficProfile('HTTP Raw', '', 'http'), id: 'http-1' };
  const soapP = { ...soapProfile(), id: 'soap-1' };
  const wsP = { ...createBlankTrafficProfile('WS', '', 'ws'), id: 'ws-1' };
  const dubboP = { ...createBlankTrafficProfile('Dubbo', '', 'dubbo'), id: 'dubbo-1' };
  const all = [httpP, soapP, wsP, dubboP];

  assert.deepEqual(
    filterGeneratorTrafficProfiles(all, { runtime: 'php', desiredProtocol: 'http' }).map(
      (p) => p.id
    ),
    ['http-1', 'soap-1']
  );
  assert.deepEqual(
    filterGeneratorTrafficProfiles(all, { runtime: 'nodejs', desiredProtocol: 'http' }).map(
      (p) => p.id
    ),
    ['http-1', 'soap-1', 'ws-1']
  );
  assert.deepEqual(
    filterGeneratorTrafficProfiles(all, {
      runtime: 'dotnet',
      desiredProtocol: 'http',
      isAsmxMode: true,
    }).map((p) => p.id),
    ['soap-1']
  );
  assert.deepEqual(
    filterGeneratorTrafficProfiles(all, { runtime: 'java', desiredProtocol: 'dubbo' }).map(
      (p) => p.id
    ),
    ['dubbo-1']
  );
  assert.deepEqual(
    filterGeneratorTrafficProfiles(all, { runtime: 'java', desiredProtocol: 'ws' }).map(
      (p) => p.id
    ),
    ['ws-1']
  );
});

test('suggestCloneName uses Copy / 副本 suffix and avoids duplicate stacking', () => {
  assert.equal(suggestCloneName('JSON API', 'zh'), 'JSON API 副本');
  assert.equal(suggestCloneName('JSON API', 'en'), 'JSON API Copy');
  assert.equal(suggestCloneName('JSON API 自定义', 'zh'), 'JSON API 副本');
  assert.equal(
    suggestCloneName('JSON API 副本', 'zh', ['JSON API', 'JSON API 副本']),
    'JSON API 副本 2'
  );
  assert.equal(
    suggestCloneName('JSON API Copy', 'en', ['JSON API', 'JSON API Copy', 'JSON API Copy 2']),
    'JSON API Copy 3'
  );
});

test('builtin stealth profile description key and cloneTrafficProfile preserve chunk delay and random', () => {
  assert.equal(
    BUILTIN_TRAFFIC_PROFILE_DESC_KEYS['nnep-json-stealth-v1'],
    'tp.builtin_desc_json_stealth'
  );
  const base = createBlankTrafficProfile('Stealth');
  base.request.chunk_delay_min_ms = 10;
  base.request.chunk_delay_max_ms = 60;
  base.request.random = { enabled: true, query_params: 1, name_length: 8, value_length: 12 };

  const cloned = cloneTrafficProfile(base, 'Stealth Copy');
  assert.equal(cloned.request.chunk_delay_min_ms, 10);
  assert.equal(cloned.request.chunk_delay_max_ms, 60);
  assert.deepEqual(cloned.request.random, base.request.random);
  assert.notEqual(cloned.request.random, base.request.random);
});
