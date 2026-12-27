import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_PORT_SCAN_ENHANCE_INPUT,
  buildPortScanEnhanceFields,
  decodeUDPPayloadHex,
  parseUDPProbePortsExpr,
  type PortScanEnhanceInput,
} from './portScanEnhanced.ts';

test('parseUDPProbePortsExpr parses lists and ranges, deduplicates and sorts', () => {
  const res = parseUDPProbePortsExpr('161, 53; 123-125 53');
  assert.equal(res.errorCode, null);
  assert.deepEqual(res.ports, [53, 123, 124, 125, 161]);
});

test('parseUDPProbePortsExpr reports invalid tokens and excess ports', () => {
  assert.equal(parseUDPProbePortsExpr('0').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('65536').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('1-100000').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('abc').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('1-257').errorCode, 'too_many_udp_ports');
  assert.equal(parseUDPProbePortsExpr('100-400').errorCode, 'too_many_udp_ports');
});

test('decodeUDPPayloadHex normalizes spaces and newlines and rejects malformed hex', () => {
  const decoded = decodeUDPPayloadHex(' 48 65\n6C6c6F ');
  assert.equal(decoded.ok, true);
  assert.equal(decoded.normalizedHex, '48656c6c6f');
  assert.deepEqual(Array.from(decoded.bytes), [0x48, 0x65, 0x6c, 0x6c, 0x6f]);
  assert.equal(decodeUDPPayloadHex('4g').ok, false);
  assert.equal(decodeUDPPayloadHex('abc').ok, false);
  assert.equal(decodeUDPPayloadHex('   ').ok, true);
});

test('buildPortScanEnhanceFields omits enhancement fields when disabled', () => {
  const res = buildPortScanEnhanceFields({ ...DEFAULT_PORT_SCAN_ENHANCE_INPUT });
  assert.equal(res.ok, true);
  if (res.ok) assert.deepEqual(res.fields, {});
});

test('buildPortScanEnhanceFields builds defaults, UDP ports and payload', () => {
  const input: PortScanEnhanceInput = {
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    grabBanners: true,
    fingerprint: true,
    bannerTimeoutMs: '50',
    bannerMaxBytes: '99999',
    udpPortsExpr: '53, 161',
    udpPayloadMode: 'hex',
    udpPayloadHex: '00 ff\n10',
    udpTimeoutMs: '20000',
    udpMaxBytes: '10',
    enhancedBudgetMs: '20000',
  };
  const res = buildPortScanEnhanceFields(input);
  assert.equal(res.ok, true);
  if (res.ok) {
    assert.deepEqual(res.fields, {
      grab_banners: true,
      fingerprint: true,
      banner_timeout_ms: 100,
      banner_max_bytes: 8192,
      udp_timeout_ms: 10000,
      udp_max_bytes: 64,
      enhanced_budget_ms: 15000,
      udp_probe_ports: [53, 161],
      udp_payload_hex: '00ff10',
    });
  }
});

test('buildPortScanEnhanceFields validates UDP payload and numeric fields', () => {
  const requiresPorts = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    grabBanners: true,
    udpPayloadMode: 'text',
    udpPayloadText: 'hello',
  });
  assert.equal(requiresPorts.ok, false);
  if (!requiresPorts.ok) assert.equal(requiresPorts.errorCode, 'udp_payload_requires_ports');

  const badHex = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '53',
    udpPayloadMode: 'hex',
    udpPayloadHex: 'zz',
  });
  assert.equal(badHex.ok, false);
  if (!badHex.ok) assert.equal(badHex.errorCode, 'invalid_udp_payload');

  const tooLarge = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '53',
    udpPayloadMode: 'text',
    udpPayloadText: 'a'.repeat(8193),
  });
  assert.equal(tooLarge.ok, false);
  if (!tooLarge.ok) assert.equal(tooLarge.errorCode, 'udp_payload_too_large');

  const badField = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    grabBanners: true,
    bannerTimeoutMs: 'not-a-number',
  });
  assert.equal(badField.ok, false);
  if (!badField.ok) {
    assert.equal(badField.errorCode, 'invalid_parameter');
    assert.equal(badField.invalidField, 'banner_timeout_ms');
  }

  const tooMany = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '1-300',
  });
  assert.equal(tooMany.ok, false);
  if (!tooMany.ok) assert.equal(tooMany.errorCode, 'too_many_udp_ports');
});

test('buildPortScanEnhanceFields sends text payload verbatim and zero defaults', () => {
  const res = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '53',
    udpPayloadMode: 'text',
    udpPayloadText: ' hello\n',
    bannerTimeoutMs: '0',
    enhancedBudgetMs: '',
  });
  assert.equal(res.ok, true);
  if (res.ok) {
    assert.equal(res.fields.udp_payload_text, ' hello\n');
    assert.equal(res.fields.banner_timeout_ms, 1200);
    assert.equal(res.fields.enhanced_budget_ms, 6000);
  }
});

test('parseUDPProbePortsExpr handles empty input, single-port ranges and reversed ranges', () => {
  assert.deepEqual(parseUDPProbePortsExpr('   '), { ports: [], errorCode: null });
  assert.deepEqual(parseUDPProbePortsExpr('53,53;53-53'), { ports: [53], errorCode: null });
  assert.equal(parseUDPProbePortsExpr('1-0').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('0-5').errorCode, 'invalid_udp_ports');
  assert.equal(parseUDPProbePortsExpr('65535-65536').errorCode, 'invalid_udp_ports');
});

test('buildPortScanEnhanceFields omits empty payloads and rejects payload without ports', () => {
  const emptyText = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    grabBanners: true,
    udpPayloadMode: 'text',
    udpPayloadText: '',
  });
  assert.equal(emptyText.ok, true);
  if (emptyText.ok) {
    assert.equal(emptyText.fields.grab_banners, true);
    assert.equal('udp_payload_text' in emptyText.fields, false);
  }

  const emptyHex = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPayloadMode: 'hex',
    udpPayloadHex: '  ',
  });
  assert.equal(emptyHex.ok, true);
  if (emptyHex.ok) assert.deepEqual(emptyHex.fields, {});

  const maxText = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '53',
    udpPayloadMode: 'text',
    udpPayloadText: 'a'.repeat(8192),
  });
  assert.equal(maxText.ok, true);

  const emptyHexWithPorts = buildPortScanEnhanceFields({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
    udpPortsExpr: '53',
    udpPayloadMode: 'hex',
    udpPayloadHex: '',
  });
  assert.equal(emptyHexWithPorts.ok, true);
  if (emptyHexWithPorts.ok) {
    assert.deepEqual(emptyHexWithPorts.fields.udp_probe_ports, [53]);
    assert.equal('udp_payload_hex' in emptyHexWithPorts.fields, false);
  }
});
