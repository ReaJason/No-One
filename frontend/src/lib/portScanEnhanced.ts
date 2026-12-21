import type { PortScanRequest } from '@/types';

export const DEFAULT_BANNER_TIMEOUT_MS = 1200;
export const MIN_BANNER_TIMEOUT_MS = 100;
export const MAX_BANNER_TIMEOUT_MS = 5000;
export const DEFAULT_BANNER_MAX_BYTES = 2048;
export const MIN_BANNER_MAX_BYTES = 64;
export const MAX_BANNER_MAX_BYTES = 8192;
export const DEFAULT_UDP_TIMEOUT_MS = 1500;
export const MIN_UDP_TIMEOUT_MS = 100;
export const MAX_UDP_TIMEOUT_MS = 10000;
export const DEFAULT_UDP_MAX_BYTES = 4096;
export const MIN_UDP_MAX_BYTES = 64;
export const MAX_UDP_MAX_BYTES = 65536;
export const MAX_UDP_PROBE_PORTS = 256;
export const MAX_UDP_PAYLOAD_BYTES = 8192;
export const DEFAULT_ENHANCED_BUDGET_MS = 6000;
export const MIN_ENHANCED_BUDGET_MS = 300;
export const MAX_ENHANCED_BUDGET_MS = 15000;

export type UDPPayloadMode = 'none' | 'hex' | 'text';

export interface PortScanEnhanceInput {
  grabBanners: boolean;
  fingerprint: boolean;
  bannerTimeoutMs: string;
  bannerMaxBytes: string;
  udpPortsExpr: string;
  udpPayloadMode: UDPPayloadMode;
  udpPayloadHex: string;
  udpPayloadText: string;
  udpTimeoutMs: string;
  udpMaxBytes: string;
  enhancedBudgetMs: string;
}

export const DEFAULT_PORT_SCAN_ENHANCE_INPUT: PortScanEnhanceInput = {
  grabBanners: false,
  fingerprint: false,
  bannerTimeoutMs: String(DEFAULT_BANNER_TIMEOUT_MS),
  bannerMaxBytes: String(DEFAULT_BANNER_MAX_BYTES),
  udpPortsExpr: '',
  udpPayloadMode: 'none',
  udpPayloadHex: '',
  udpPayloadText: '',
  udpTimeoutMs: String(DEFAULT_UDP_TIMEOUT_MS),
  udpMaxBytes: String(DEFAULT_UDP_MAX_BYTES),
  enhancedBudgetMs: String(DEFAULT_ENHANCED_BUDGET_MS),
};

export type PortScanEnhanceFields = Pick<
  PortScanRequest,
  | 'grab_banners'
  | 'fingerprint'
  | 'banner_timeout_ms'
  | 'banner_max_bytes'
  | 'udp_probe_ports'
  | 'udp_payload_hex'
  | 'udp_payload_text'
  | 'udp_timeout_ms'
  | 'udp_max_bytes'
  | 'enhanced_budget_ms'
>;

export type PortScanEnhanceErrorCode =
  | 'invalid_udp_ports'
  | 'too_many_udp_ports'
  | 'invalid_udp_payload'
  | 'udp_payload_too_large'
  | 'udp_payload_requires_ports'
  | 'invalid_parameter';

export type PortScanEnhanceErrorField =
  | 'banner_timeout_ms'
  | 'banner_max_bytes'
  | 'udp_timeout_ms'
  | 'udp_max_bytes'
  | 'enhanced_budget_ms';

export type BuildPortScanEnhanceResult =
  | { ok: true; fields: PortScanEnhanceFields }
  | {
      ok: false;
      errorCode: PortScanEnhanceErrorCode;
      invalidToken?: string;
      invalidField?: PortScanEnhanceErrorField;
    };

export interface ParseUDPPortsResult {
  ports: number[];
  errorCode: 'invalid_udp_ports' | 'too_many_udp_ports' | null;
  invalidToken?: string;
}

export function parseUDPProbePortsExpr(expr: string): ParseUDPPortsResult {
  const tokens = expr
    .trim()
    .split(/[\s,;]+/)
    .map((item) => item.trim())
    .filter(Boolean);
  if (tokens.length === 0) return { ports: [], errorCode: null };
  const ports = new Set<number>();
  for (const token of tokens) {
    const rangeMatch = /^(\d+)-(\d+)$/.exec(token);
    if (rangeMatch) {
      const start = Number(rangeMatch[1]);
      const end = Number(rangeMatch[2]);
      if (
        !Number.isSafeInteger(start) ||
        !Number.isSafeInteger(end) ||
        start < 1 ||
        end > 65535 ||
        start > end
      ) {
        return { ports: [], errorCode: 'invalid_udp_ports', invalidToken: token };
      }
      if (end - start + 1 > MAX_UDP_PROBE_PORTS) {
        return { ports: [], errorCode: 'too_many_udp_ports' };
      }
      for (let port = start; port <= end; port += 1) {
        ports.add(port);
        if (ports.size > MAX_UDP_PROBE_PORTS) {
          return { ports: [], errorCode: 'too_many_udp_ports' };
        }
      }
      continue;
    }
    if (!/^\d+$/.test(token)) {
      return { ports: [], errorCode: 'invalid_udp_ports', invalidToken: token };
    }
    const port = Number(token);
    if (!Number.isSafeInteger(port) || port < 1 || port > 65535) {
      return { ports: [], errorCode: 'invalid_udp_ports', invalidToken: token };
    }
    ports.add(port);
    if (ports.size > MAX_UDP_PROBE_PORTS) {
      return { ports: [], errorCode: 'too_many_udp_ports' };
    }
  }
  return { ports: Array.from(ports).sort((a, b) => a - b), errorCode: null };
}

export interface DecodedHexPayload {
  ok: boolean;
  bytes: Uint8Array;
  normalizedHex: string;
}

export function decodeUDPPayloadHex(raw: string): DecodedHexPayload {
  const cleaned = raw.replace(/[\t\n\v\f\r ]/g, '');
  if (!cleaned) return { ok: true, bytes: new Uint8Array(0), normalizedHex: '' };
  if (cleaned.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(cleaned)) {
    return { ok: false, bytes: new Uint8Array(0), normalizedHex: '' };
  }
  const bytes = new Uint8Array(cleaned.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(cleaned.slice(i * 2, i * 2 + 2), 16);
  }
  return { ok: true, bytes, normalizedHex: cleaned.toLowerCase() };
}

function parseClampedField(raw: string, fallback: number, min: number, max: number): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return fallback;
  if (!/^[+-]?\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value)) return null;
  if (value === 0) return fallback;
  return Math.min(max, Math.max(min, value));
}

function parseEnhanceNumber(
  raw: string,
  fallback: number,
  min: number,
  max: number,
  field: PortScanEnhanceErrorField
):
  | { ok: true; value: number }
  | { ok: false; errorCode: 'invalid_parameter'; invalidField: PortScanEnhanceErrorField } {
  const value = parseClampedField(raw, fallback, min, max);
  if (value === null) return { ok: false, errorCode: 'invalid_parameter', invalidField: field };
  return { ok: true, value };
}

export function buildPortScanEnhanceFields(
  input: PortScanEnhanceInput
): BuildPortScanEnhanceResult {
  const portParsed = parseUDPProbePortsExpr(input.udpPortsExpr);
  if (portParsed.errorCode === 'invalid_udp_ports') {
    return {
      ok: false,
      errorCode: 'invalid_udp_ports',
      invalidToken: portParsed.invalidToken,
    };
  }
  if (portParsed.errorCode === 'too_many_udp_ports') {
    return { ok: false, errorCode: 'too_many_udp_ports' };
  }

  let payloadHex: string | undefined;
  let payloadText: string | undefined;
  let hasPayload = false;
  if (input.udpPayloadMode === 'hex' && input.udpPayloadHex.trim() !== '') {
    hasPayload = true;
    if (portParsed.ports.length === 0) {
      return { ok: false, errorCode: 'udp_payload_requires_ports' };
    }
    const decoded = decodeUDPPayloadHex(input.udpPayloadHex);
    if (!decoded.ok) return { ok: false, errorCode: 'invalid_udp_payload' };
    if (decoded.bytes.length > MAX_UDP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'udp_payload_too_large' };
    }
    payloadHex = decoded.normalizedHex;
  } else if (input.udpPayloadMode === 'text' && input.udpPayloadText !== '') {
    hasPayload = true;
    if (portParsed.ports.length === 0) {
      return { ok: false, errorCode: 'udp_payload_requires_ports' };
    }
    const byteLength = new TextEncoder().encode(input.udpPayloadText).length;
    if (byteLength > MAX_UDP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'udp_payload_too_large' };
    }
    payloadText = input.udpPayloadText;
  }
  if (hasPayload && portParsed.ports.length === 0) {
    return { ok: false, errorCode: 'udp_payload_requires_ports' };
  }

  const enabled = input.grabBanners || input.fingerprint || portParsed.ports.length > 0;
  if (!enabled) {
    return { ok: true, fields: {} };
  }

  const bannerTimeout = parseEnhanceNumber(
    input.bannerTimeoutMs,
    DEFAULT_BANNER_TIMEOUT_MS,
    MIN_BANNER_TIMEOUT_MS,
    MAX_BANNER_TIMEOUT_MS,
    'banner_timeout_ms'
  );
  if (!bannerTimeout.ok) {
    return {
      ok: false,
      errorCode: 'invalid_parameter',
      invalidField: bannerTimeout.invalidField,
    };
  }
  const bannerMaxBytes = parseEnhanceNumber(
    input.bannerMaxBytes,
    DEFAULT_BANNER_MAX_BYTES,
    MIN_BANNER_MAX_BYTES,
    MAX_BANNER_MAX_BYTES,
    'banner_max_bytes'
  );
  if (!bannerMaxBytes.ok) {
    return {
      ok: false,
      errorCode: 'invalid_parameter',
      invalidField: bannerMaxBytes.invalidField,
    };
  }
  const udpTimeout = parseEnhanceNumber(
    input.udpTimeoutMs,
    DEFAULT_UDP_TIMEOUT_MS,
    MIN_UDP_TIMEOUT_MS,
    MAX_UDP_TIMEOUT_MS,
    'udp_timeout_ms'
  );
  if (!udpTimeout.ok) {
    return {
      ok: false,
      errorCode: 'invalid_parameter',
      invalidField: udpTimeout.invalidField,
    };
  }
  const udpMaxBytes = parseEnhanceNumber(
    input.udpMaxBytes,
    DEFAULT_UDP_MAX_BYTES,
    MIN_UDP_MAX_BYTES,
    MAX_UDP_MAX_BYTES,
    'udp_max_bytes'
  );
  if (!udpMaxBytes.ok) {
    return {
      ok: false,
      errorCode: 'invalid_parameter',
      invalidField: udpMaxBytes.invalidField,
    };
  }
  const budget = parseEnhanceNumber(
    input.enhancedBudgetMs,
    DEFAULT_ENHANCED_BUDGET_MS,
    MIN_ENHANCED_BUDGET_MS,
    MAX_ENHANCED_BUDGET_MS,
    'enhanced_budget_ms'
  );
  if (!budget.ok) {
    return {
      ok: false,
      errorCode: 'invalid_parameter',
      invalidField: budget.invalidField,
    };
  }

  const fields: PortScanEnhanceFields = {
    grab_banners: input.grabBanners,
    fingerprint: input.fingerprint,
    banner_timeout_ms: bannerTimeout.value,
    banner_max_bytes: bannerMaxBytes.value,
    udp_timeout_ms: udpTimeout.value,
    udp_max_bytes: udpMaxBytes.value,
    enhanced_budget_ms: budget.value,
  };
  if (portParsed.ports.length > 0) {
    fields.udp_probe_ports = portParsed.ports;
  }
  if (payloadHex !== undefined) fields.udp_payload_hex = payloadHex;
  if (payloadText !== undefined) fields.udp_payload_text = payloadText;
  return { ok: true, fields };
}
