import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildDNSBulkRequest,
  buildDNSQueryRequest,
  buildHostPortProbeRequest,
  buildICMPProbeRequest,
  buildTCPProbeRequest,
  buildUDPProbeRequest,
  decodeReconHexPayload,
  normalizeDNSName,
  normalizeReconHost,
  normalizeReconServer,
  normalizeRecordType,
  normalizeResolverMode,
  parseClampedInteger,
  parsePortInput,
  splitDNSNamesInput,
} from './recon.ts';

test('normalizeDNSName mirrors backend trimming and validation', () => {
  assert.deepEqual(normalizeDNSName(' Example.COM. '), { ok: true, name: 'Example.COM' });
  assert.deepEqual(normalizeDNSName(''), { ok: false, errorCode: 'invalid_name' });
  assert.deepEqual(normalizeDNSName('.'), { ok: false, errorCode: 'invalid_name' });
  assert.deepEqual(normalizeDNSName('bad/name'), { ok: false, errorCode: 'invalid_name' });
  assert.deepEqual(normalizeDNSName('a..b'), { ok: false, errorCode: 'invalid_name' });
  assert.deepEqual(normalizeDNSName(`${'a'.repeat(64)}.local`), {
    ok: false,
    errorCode: 'invalid_name',
  });
  assert.deepEqual(normalizeDNSName(`a:53.local`), { ok: false, errorCode: 'invalid_name' });
});

test('server, host, record type and name splitting mirror backend validation', () => {
  assert.deepEqual(normalizeReconServer(''), { ok: true, server: '' });
  assert.deepEqual(normalizeReconServer(' [2001:db8::1] '), {
    ok: true,
    server: '2001:db8::1',
  });
  assert.deepEqual(normalizeReconServer('[]'), { ok: false, errorCode: 'invalid_server' });
  assert.deepEqual(normalizeReconServer('bad server'), { ok: false, errorCode: 'invalid_server' });
  assert.deepEqual(normalizeReconHost(' [::1] '), { ok: true, host: '::1' });
  assert.deepEqual(normalizeReconHost(''), { ok: false, errorCode: 'invalid_host' });
  assert.deepEqual(normalizeReconHost('host/path'), { ok: false, errorCode: 'invalid_host' });
  assert.deepEqual(normalizeRecordType(''), { ok: true, recordType: 'A' });
  assert.deepEqual(normalizeRecordType(' mx '), { ok: true, recordType: 'MX' });
  assert.deepEqual(normalizeRecordType('BOGUS'), {
    ok: false,
    errorCode: 'invalid_record_type',
  });
  assert.deepEqual(normalizeResolverMode(''), { ok: true, resolverMode: 'dns' });
  assert.deepEqual(normalizeResolverMode(' SYSTEM '), { ok: true, resolverMode: 'system' });
  assert.deepEqual(normalizeResolverMode('recursive'), {
    ok: false,
    errorCode: 'invalid_resolver_mode',
  });
  assert.deepEqual(splitDNSNamesInput('a.test, b.test;c.test\n d.test'), [
    'a.test',
    'b.test',
    'c.test',
    'd.test',
  ]);
});

test('port, integer clamping and hex payload helpers mirror backend ranges', () => {
  assert.deepEqual(parsePortInput('', 53), { ok: true, port: 53 });
  assert.deepEqual(parsePortInput('0', 445), { ok: true, port: 445 });
  assert.deepEqual(parsePortInput('445'), { ok: true, port: 445 });
  assert.deepEqual(parsePortInput(''), { ok: false, errorCode: 'invalid_port' });
  assert.deepEqual(parsePortInput('70000'), { ok: false, errorCode: 'invalid_port' });
  assert.equal(parseClampedInteger('', 3000, 100, 10000), 3000);
  assert.equal(parseClampedInteger('0', 3000, 100, 10000), 3000);
  assert.equal(parseClampedInteger('99999', 3000, 100, 10000), 10000);
  assert.equal(parseClampedInteger('abc', 3000, 100, 10000), null);
  assert.deepEqual(decodeReconHexPayload(' 0a\n0B '), {
    ok: true,
    normalizedHex: '0a0b',
    byteLength: 2,
  });
  assert.equal(decodeReconHexPayload('0').ok, false);
  assert.equal(decodeReconHexPayload('zz').ok, false);
});

test('buildDNSQueryRequest normalizes fields and omits empty server', () => {
  const res = buildDNSQueryRequest({
    name: 'example.com.',
    recordType: 'aaaa',
    resolverMode: 'dns',
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
  });
  assert.deepEqual(res, {
    ok: true,
    request: {
      name: 'example.com',
      record_type: 'AAAA',
      resolver_mode: 'dns',
      server_port: 53,
      timeout_ms: 3000,
    },
  });
  const withServer = buildDNSQueryRequest({
    name: 'example.com',
    recordType: 'A',
    resolverMode: 'dns',
    server: '[::1]',
    serverPort: '0',
    timeoutMs: '99999',
  });
  assert.equal(withServer.ok, true);
  if (withServer.ok) {
    assert.equal(withServer.request.server, '::1');
    assert.equal(withServer.request.server_port, 53);
    assert.equal(withServer.request.timeout_ms, 10000);
  }
  const system = buildDNSQueryRequest({
    name: 'example.com',
    recordType: 'A',
    resolverMode: 'system',
    server: '127.0.0.1',
    serverPort: '5353',
    timeoutMs: '3000',
  });
  assert.deepEqual(system, {
    ok: true,
    request: {
      name: 'example.com',
      record_type: 'A',
      resolver_mode: 'system',
      timeout_ms: 3000,
    },
  });
  const invalidMode = buildDNSQueryRequest({
    name: 'example.com',
    recordType: 'A',
    resolverMode: 'recursive',
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
  });
  assert.equal(invalidMode.ok, false);
  if (!invalidMode.ok) assert.equal(invalidMode.errorCode, 'invalid_resolver_mode');
});

test('buildDNSBulkRequest parses, validates, deduplicates names and clamps concurrency', () => {
  const res = buildDNSBulkRequest({
    namesText: 'Example.com, example.com; api.test.\n',
    recordType: 'A',
    resolverMode: 'dns',
    server: '',
    serverPort: '',
    timeoutMs: '',
    concurrency: '128',
  });
  assert.equal(res.ok, true);
  if (res.ok) {
    assert.deepEqual(res.request.names, ['Example.com', 'api.test']);
    assert.equal(res.request.concurrency, 32);
    assert.equal(res.request.resolver_mode, 'dns');
    assert.equal(res.request.server_port, 53);
    assert.equal(res.request.timeout_ms, 3000);
  }
  const empty = buildDNSBulkRequest({
    namesText: ' , ; ',
    recordType: 'A',
    resolverMode: 'dns',
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
    concurrency: '8',
  });
  assert.equal(empty.ok, false);
  if (!empty.ok) assert.equal(empty.errorCode, 'invalid_names');
  const invalid = buildDNSBulkRequest({
    namesText: 'ok.test, bad/name',
    recordType: 'A',
    resolverMode: 'dns',
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
    concurrency: '8',
  });
  assert.equal(invalid.ok, false);
  if (!invalid.ok) assert.equal(invalid.errorCode, 'invalid_name');
  const tooMany = buildDNSBulkRequest({
    namesText: Array.from({ length: 257 }, (_, i) => `h${i}.test`).join(' '),
    recordType: 'A',
    resolverMode: 'dns',
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
    concurrency: '8',
  });
  assert.equal(tooMany.ok, false);
  if (!tooMany.ok) assert.equal(tooMany.errorCode, 'too_many_names');
});

test('buildUDPProbeRequest encodes hex or text payload and validates limits', () => {
  const hexRes = buildUDPProbeRequest({
    host: ' [::1] ',
    port: '53',
    payloadMode: 'hex',
    payloadHex: '00 ff\n10',
    payloadText: 'ignored',
    expectResponse: true,
    timeoutMs: '0',
    maxBytes: '10',
  });
  assert.equal(hexRes.ok, true);
  if (hexRes.ok) {
    assert.deepEqual(hexRes.request, {
      host: '::1',
      port: 53,
      payload_hex: '00ff10',
      expect_response: true,
      timeout_ms: 1500,
      max_bytes: 64,
    });
  }
  const textRes = buildUDPProbeRequest({
    host: '127.0.0.1',
    port: '161',
    payloadMode: 'text',
    payloadHex: '',
    payloadText: ' hello\n',
    expectResponse: false,
    timeoutMs: '20000',
    maxBytes: '999999',
  });
  assert.equal(textRes.ok, true);
  if (textRes.ok) {
    assert.equal(textRes.request.payload_text, ' hello\n');
    assert.equal(textRes.request.expect_response, false);
    assert.equal(textRes.request.timeout_ms, 10000);
    assert.equal(textRes.request.max_bytes, 65536);
  }
  const badHex = buildUDPProbeRequest({
    host: '127.0.0.1',
    port: '53',
    payloadMode: 'hex',
    payloadHex: 'xyz',
    payloadText: '',
    expectResponse: true,
    timeoutMs: '1500',
    maxBytes: '4096',
  });
  assert.equal(badHex.ok, false);
  if (!badHex.ok) assert.equal(badHex.errorCode, 'invalid_payload');
  const tooLarge = buildUDPProbeRequest({
    host: '127.0.0.1',
    port: '53',
    payloadMode: 'text',
    payloadHex: '',
    payloadText: 'a'.repeat(8193),
    expectResponse: true,
    timeoutMs: '1500',
    maxBytes: '4096',
  });
  assert.equal(tooLarge.ok, false);
  if (!tooLarge.ok) assert.equal(tooLarge.errorCode, 'invalid_payload');
});

test('buildTCPProbeRequest encodes payloads and enforces payload and response limits', () => {
  const hexRes = buildTCPProbeRequest({
    host: ' [2001:db8::1] ',
    port: '443',
    payloadMode: 'hex',
    payloadHex: '48 45\n4c',
    payloadText: 'ignored',
    readResponse: false,
    timeoutMs: '0',
    maxBytes: '10',
  });
  assert.deepEqual(hexRes, {
    ok: true,
    request: {
      host: '2001:db8::1',
      port: 443,
      payload_hex: '48454c',
      read_response: false,
      timeout_ms: 3000,
      max_bytes: 64,
    },
  });

  const textRes = buildTCPProbeRequest({
    host: '127.0.0.1',
    port: '80',
    payloadMode: 'text',
    payloadHex: '',
    payloadText: 'HEAD / HTTP/1.0\r\n\r\n',
    readResponse: true,
    timeoutMs: '20000',
    maxBytes: '999999',
  });
  assert.equal(textRes.ok, true);
  if (textRes.ok) {
    assert.equal(textRes.request.payload_text, 'HEAD / HTTP/1.0\r\n\r\n');
    assert.equal(textRes.request.timeout_ms, 15000);
    assert.equal(textRes.request.max_bytes, 65536);
  }

  const badPayload = buildTCPProbeRequest({
    host: '127.0.0.1',
    port: '80',
    payloadMode: 'hex',
    payloadHex: 'xyz',
    payloadText: '',
    readResponse: true,
    timeoutMs: '3000',
    maxBytes: '8192',
  });
  assert.equal(badPayload.ok, false);
  if (!badPayload.ok) assert.equal(badPayload.errorCode, 'invalid_payload');

  const overLimit = buildTCPProbeRequest({
    host: '127.0.0.1',
    port: '80',
    payloadMode: 'text',
    payloadHex: '',
    payloadText: 'a'.repeat(1_048_577),
    readResponse: true,
    timeoutMs: '3000',
    maxBytes: '8192',
  });
  assert.equal(overLimit.ok, false);
  if (!overLimit.ok) assert.equal(overLimit.errorCode, 'invalid_payload');
});

test('buildICMPProbeRequest validates host and clamps timeout', () => {
  assert.deepEqual(
    buildICMPProbeRequest({
      host: ' [::1] ',
      timeoutMs: '99999',
    }),
    {
      ok: true,
      request: { host: '::1', timeout_ms: 15000 },
    }
  );
  const invalidHost = buildICMPProbeRequest({ host: 'bad host', timeoutMs: '3000' });
  assert.equal(invalidHost.ok, false);
  if (!invalidHost.ok) assert.equal(invalidHost.errorCode, 'invalid_host');
});

test('buildHostPortProbeRequest applies action defaults and validates inputs', () => {
  const ms17 = buildHostPortProbeRequest('ms17_probe', {
    host: '10.0.0.5',
    port: '',
    timeoutMs: '',
  });
  assert.deepEqual(ms17, {
    ok: true,
    request: { host: '10.0.0.5', port: 445, timeout_ms: 4000 },
  });
  const netbios = buildHostPortProbeRequest('netbios_probe', {
    host: '10.0.0.5',
    port: '0',
    timeoutMs: '50',
  });
  assert.deepEqual(netbios, {
    ok: true,
    request: { host: '10.0.0.5', port: 137, timeout_ms: 200 },
  });
  const unknown = buildHostPortProbeRequest('bogus', {
    host: '10.0.0.5',
    port: '445',
    timeoutMs: '3000',
  });
  assert.equal(unknown.ok, false);
  if (!unknown.ok) assert.equal(unknown.errorCode, 'unknown_action');
});
