import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildDNSBulkRequest,
  buildDNSQueryRequest,
  buildHostPortProbeRequest,
  buildUDPProbeRequest,
  decodeReconHexPayload,
  normalizeDNSName,
  normalizeReconHost,
  normalizeReconServer,
  normalizeRecordType,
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
    server: '',
    serverPort: '53',
    timeoutMs: '3000',
  });
  assert.deepEqual(res, {
    ok: true,
    request: {
      name: 'example.com',
      record_type: 'AAAA',
      server_port: 53,
      timeout_ms: 3000,
    },
  });
  const withServer = buildDNSQueryRequest({
    name: 'example.com',
    recordType: 'A',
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
});

test('buildDNSBulkRequest parses, validates, deduplicates names and clamps concurrency', () => {
  const res = buildDNSBulkRequest({
    namesText: 'Example.com, example.com; api.test.\n',
    recordType: 'A',
    server: '',
    serverPort: '',
    timeoutMs: '',
    concurrency: '128',
  });
  assert.equal(res.ok, true);
  if (res.ok) {
    assert.deepEqual(res.request.names, ['Example.com', 'api.test']);
    assert.equal(res.request.concurrency, 32);
    assert.equal(res.request.server_port, 53);
    assert.equal(res.request.timeout_ms, 3000);
  }
  const empty = buildDNSBulkRequest({
    namesText: ' , ; ',
    recordType: 'A',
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
    timeoutMs: '0',
    maxBytes: '10',
  });
  assert.equal(hexRes.ok, true);
  if (hexRes.ok) {
    assert.deepEqual(hexRes.request, {
      host: '::1',
      port: 53,
      payload_hex: '00ff10',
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
    timeoutMs: '20000',
    maxBytes: '999999',
  });
  assert.equal(textRes.ok, true);
  if (textRes.ok) {
    assert.equal(textRes.request.payload_text, ' hello\n');
    assert.equal(textRes.request.timeout_ms, 10000);
    assert.equal(textRes.request.max_bytes, 65536);
  }
  const badHex = buildUDPProbeRequest({
    host: '127.0.0.1',
    port: '53',
    payloadMode: 'hex',
    payloadHex: 'xyz',
    payloadText: '',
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
    timeoutMs: '1500',
    maxBytes: '4096',
  });
  assert.equal(tooLarge.ok, false);
  if (!tooLarge.ok) assert.equal(tooLarge.errorCode, 'invalid_payload');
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
