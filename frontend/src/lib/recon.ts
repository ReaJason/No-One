import type {
  ReconDNSBulkRequest,
  ReconDNSQueryRequest,
  ReconHostPortRequest,
  ReconICMPProbeRequest,
  ReconResolverMode,
  ReconTCPProbeRequest,
  ReconUDPProbeRequest,
} from '@/types';

export const RECON_RECORD_TYPES = [
  'A',
  'AAAA',
  'CNAME',
  'MX',
  'TXT',
  'NS',
  'PTR',
  'SRV',
  'CAA',
  'SOA',
  'ANY',
] as const;

export type ReconRecordType = (typeof RECON_RECORD_TYPES)[number];

export const RECON_RESOLVER_MODES = ['dns', 'system'] as const;

export const DEFAULT_DNS_SERVER_PORT = 53;
export const DEFAULT_DNS_TIMEOUT_MS = 3000;
export const MIN_DNS_TIMEOUT_MS = 100;
export const MAX_DNS_TIMEOUT_MS = 10000;
export const MAX_DNS_BULK_NAMES = 256;
export const DEFAULT_DNS_BULK_CONCURRENCY = 8;
export const MAX_DNS_BULK_CONCURRENCY = 32;

export const DEFAULT_TCP_TIMEOUT_MS = 3000;
export const MIN_TCP_TIMEOUT_MS = 100;
export const MAX_TCP_TIMEOUT_MS = 15000;
export const MAX_TCP_PAYLOAD_BYTES = 1048576;
export const DEFAULT_TCP_MAX_BYTES = 8192;
export const MIN_TCP_MAX_BYTES = 64;
export const MAX_TCP_MAX_BYTES = 65536;

export const DEFAULT_ICMP_TIMEOUT_MS = 3000;
export const MIN_ICMP_TIMEOUT_MS = 100;
export const MAX_ICMP_TIMEOUT_MS = 15000;

export const DEFAULT_UDP_TIMEOUT_MS = 1500;
export const MIN_UDP_TIMEOUT_MS = 100;
export const MAX_UDP_TIMEOUT_MS = 10000;
export const MAX_UDP_PAYLOAD_BYTES = 8192;
export const DEFAULT_UDP_MAX_BYTES = 4096;
export const MIN_UDP_MAX_BYTES = 64;
export const MAX_UDP_MAX_BYTES = 65536;

export const MIN_PROBE_TIMEOUT_MS = 200;
export const MAX_PROBE_TIMEOUT_MS = 15000;

export const PROBE_DEFAULTS = {
  smb_probe: { port: 445, timeoutMs: 3000 },
  netbios_probe: { port: 137, timeoutMs: 2500 },
  oxid_probe: { port: 135, timeoutMs: 3000 },
  ms17_probe: { port: 445, timeoutMs: 4000 },
} as const;

export type HostProbeAction = keyof typeof PROBE_DEFAULTS;

export type ReconBuildErrorCode =
  | 'invalid_name'
  | 'invalid_names'
  | 'too_many_names'
  | 'invalid_record_type'
  | 'invalid_server'
  | 'invalid_resolver_mode'
  | 'invalid_host'
  | 'invalid_port'
  | 'invalid_payload'
  | 'invalid_timeout'
  | 'invalid_concurrency'
  | 'invalid_max_bytes'
  | 'unknown_action';

export type ReconBuildResult<T> =
  | { ok: true; request: T }
  | { ok: false; errorCode: ReconBuildErrorCode; detail?: string };

export interface DNSQueryFormInput {
  name: string;
  recordType: string;
  resolverMode: string;
  server: string;
  serverPort: string;
  timeoutMs: string;
}

export interface DNSBulkFormInput {
  namesText: string;
  recordType: string;
  resolverMode: string;
  server: string;
  serverPort: string;
  timeoutMs: string;
  concurrency: string;
}

export interface UDPProbeFormInput {
  host: string;
  port: string;
  payloadMode: 'none' | 'hex' | 'text';
  payloadHex: string;
  payloadText: string;
  expectResponse: boolean;
  timeoutMs: string;
  maxBytes: string;
}

export interface TCPProbeFormInput {
  host: string;
  port: string;
  payloadMode: 'none' | 'hex' | 'text';
  payloadHex: string;
  payloadText: string;
  readResponse: boolean;
  timeoutMs: string;
  maxBytes: string;
}

export interface ICMPProbeFormInput {
  host: string;
  timeoutMs: string;
}

export interface HostProbeFormInput {
  host: string;
  port: string;
  timeoutMs: string;
}

export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

export function splitDNSNamesInput(raw: string): string[] {
  const fields = raw
    .split(/[,; \t\r\n]+/)
    .map((item) => item.trim())
    .filter(Boolean);
  return fields;
}

export function normalizeDNSName(
  raw: string
): { ok: true; name: string } | { ok: false; errorCode: 'invalid_name' } {
  const trimmed = raw.trim();
  const name = trimmed.endsWith('.') ? trimmed.slice(0, -1) : trimmed;
  if (!name) return { ok: false, errorCode: 'invalid_name' };
  if (utf8ByteLength(name) > 253) return { ok: false, errorCode: 'invalid_name' };
  for (const ch of name) {
    const code = ch.codePointAt(0) ?? 0;
    if (
      code <= 0x20 ||
      code === 0x7f ||
      ch === '/' ||
      ch === '\\' ||
      ch === '?' ||
      ch === '#' ||
      ch === '@' ||
      ch === ':'
    ) {
      return { ok: false, errorCode: 'invalid_name' };
    }
  }
  for (const label of name.split('.')) {
    if (!label || utf8ByteLength(label) > 63) {
      return { ok: false, errorCode: 'invalid_name' };
    }
  }
  return { ok: true, name };
}

export function normalizeReconServer(
  raw: string
): { ok: true; server: string } | { ok: false; errorCode: 'invalid_server' } {
  const server = raw.trim();
  if (!server) return { ok: true, server: '' };
  const trimmed = server.replace(/^\[+/, '').replace(/\]+$/, '');
  if (!trimmed || utf8ByteLength(trimmed) > 253 || /[ \t\r\n/\\?#@]/.test(trimmed)) {
    return { ok: false, errorCode: 'invalid_server' };
  }
  return { ok: true, server: trimmed };
}

export function normalizeResolverMode(
  raw: string
):
  | { ok: true; resolverMode: ReconResolverMode }
  | { ok: false; errorCode: 'invalid_resolver_mode' } {
  const value = raw.trim().toLowerCase();
  if (!value || value === 'dns') return { ok: true, resolverMode: 'dns' };
  if (value === 'system') return { ok: true, resolverMode: 'system' };
  return { ok: false, errorCode: 'invalid_resolver_mode' };
}

export function normalizeReconHost(
  raw: string
): { ok: true; host: string } | { ok: false; errorCode: 'invalid_host' } {
  let host = raw.trim();
  if (!host) return { ok: false, errorCode: 'invalid_host' };
  if (utf8ByteLength(host) > 253) return { ok: false, errorCode: 'invalid_host' };
  if (/[ \t\r\n/\\?#@]/.test(host)) return { ok: false, errorCode: 'invalid_host' };
  if (host.startsWith('[') && host.endsWith(']')) {
    host = host.slice(1, -1);
  }
  return { ok: true, host };
}

export function normalizeRecordType(
  raw: string
): { ok: true; recordType: string } | { ok: false; errorCode: 'invalid_record_type' } {
  const value = raw.trim().toUpperCase();
  if (!value) return { ok: true, recordType: 'A' };
  if ((RECON_RECORD_TYPES as readonly string[]).includes(value)) {
    return { ok: true, recordType: value };
  }
  return { ok: false, errorCode: 'invalid_record_type' };
}

export function parsePortInput(
  raw: string,
  fallback?: number
): { ok: true; port: number } | { ok: false; errorCode: 'invalid_port' } {
  const trimmed = raw.trim();
  if (!trimmed) {
    if (fallback !== undefined) return { ok: true, port: fallback };
    return { ok: false, errorCode: 'invalid_port' };
  }
  if (!/^[+-]?\d+$/.test(trimmed)) return { ok: false, errorCode: 'invalid_port' };
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value)) return { ok: false, errorCode: 'invalid_port' };
  if (value === 0) {
    if (fallback !== undefined) return { ok: true, port: fallback };
    return { ok: false, errorCode: 'invalid_port' };
  }
  if (value < 1 || value > 65535) return { ok: false, errorCode: 'invalid_port' };
  return { ok: true, port: value };
}

export function parseClampedInteger(
  raw: string,
  fallback: number,
  min: number,
  max: number
): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return fallback;
  if (!/^[+-]?\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value)) return null;
  if (value === 0) return fallback;
  return Math.min(max, Math.max(min, value));
}

export interface DecodedReconHexPayload {
  ok: boolean;
  normalizedHex: string;
  byteLength: number;
}

export function decodeReconHexPayload(raw: string): DecodedReconHexPayload {
  const cleaned = raw.replace(/[\t\n\v\f\r ]/g, '');
  if (!cleaned) return { ok: true, normalizedHex: '', byteLength: 0 };
  if (cleaned.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(cleaned)) {
    return { ok: false, normalizedHex: '', byteLength: 0 };
  }
  return {
    ok: true,
    normalizedHex: cleaned.toLowerCase(),
    byteLength: cleaned.length / 2,
  };
}

export function buildDNSQueryRequest(
  input: DNSQueryFormInput
): ReconBuildResult<ReconDNSQueryRequest> {
  const name = normalizeDNSName(input.name);
  if (!name.ok) return { ok: false, errorCode: name.errorCode };
  const recordType = normalizeRecordType(input.recordType);
  if (!recordType.ok) return { ok: false, errorCode: recordType.errorCode };
  const resolverMode = normalizeResolverMode(input.resolverMode);
  if (!resolverMode.ok) return { ok: false, errorCode: resolverMode.errorCode };
  const timeout = parseClampedInteger(
    input.timeoutMs,
    DEFAULT_DNS_TIMEOUT_MS,
    MIN_DNS_TIMEOUT_MS,
    MAX_DNS_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  const request: ReconDNSQueryRequest = {
    name: name.name,
    record_type: recordType.recordType,
    resolver_mode: resolverMode.resolverMode,
    timeout_ms: timeout,
  };
  if (resolverMode.resolverMode === 'dns') {
    const server = normalizeReconServer(input.server);
    if (!server.ok) return { ok: false, errorCode: server.errorCode };
    const port = parsePortInput(input.serverPort, DEFAULT_DNS_SERVER_PORT);
    if (!port.ok) return { ok: false, errorCode: port.errorCode };
    request.server_port = port.port;
    if (server.server) request.server = server.server;
  }
  return { ok: true, request };
}

export function buildDNSBulkRequest(
  input: DNSBulkFormInput
): ReconBuildResult<ReconDNSBulkRequest> {
  const candidates = splitDNSNamesInput(input.namesText);
  if (candidates.length === 0) return { ok: false, errorCode: 'invalid_names' };
  if (candidates.length > MAX_DNS_BULK_NAMES) {
    return { ok: false, errorCode: 'too_many_names' };
  }
  const recordType = normalizeRecordType(input.recordType);
  if (!recordType.ok) return { ok: false, errorCode: recordType.errorCode };
  const resolverMode = normalizeResolverMode(input.resolverMode);
  if (!resolverMode.ok) return { ok: false, errorCode: resolverMode.errorCode };
  const timeout = parseClampedInteger(
    input.timeoutMs,
    DEFAULT_DNS_TIMEOUT_MS,
    MIN_DNS_TIMEOUT_MS,
    MAX_DNS_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  const concurrency = parseClampedInteger(
    input.concurrency,
    DEFAULT_DNS_BULK_CONCURRENCY,
    1,
    MAX_DNS_BULK_CONCURRENCY
  );
  if (concurrency === null) return { ok: false, errorCode: 'invalid_concurrency' };

  const seen = new Set<string>();
  const names: string[] = [];
  for (const candidate of candidates) {
    const validated = normalizeDNSName(candidate);
    if (!validated.ok) {
      return { ok: false, errorCode: validated.errorCode, detail: candidate };
    }
    const key = validated.name.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    names.push(validated.name);
    if (names.length > MAX_DNS_BULK_NAMES) {
      return { ok: false, errorCode: 'too_many_names' };
    }
  }
  if (names.length === 0) return { ok: false, errorCode: 'invalid_names' };
  const request: ReconDNSBulkRequest = {
    names,
    record_type: recordType.recordType,
    resolver_mode: resolverMode.resolverMode,
    timeout_ms: timeout,
    concurrency,
  };
  if (resolverMode.resolverMode === 'dns') {
    const server = normalizeReconServer(input.server);
    if (!server.ok) return { ok: false, errorCode: server.errorCode };
    const port = parsePortInput(input.serverPort, DEFAULT_DNS_SERVER_PORT);
    if (!port.ok) return { ok: false, errorCode: port.errorCode };
    request.server_port = port.port;
    if (server.server) request.server = server.server;
  }
  return { ok: true, request };
}

export function buildUDPProbeRequest(
  input: UDPProbeFormInput
): ReconBuildResult<ReconUDPProbeRequest> {
  const host = normalizeReconHost(input.host);
  if (!host.ok) return { ok: false, errorCode: host.errorCode };
  const port = parsePortInput(input.port);
  if (!port.ok) return { ok: false, errorCode: port.errorCode };

  let payloadHex: string | undefined;
  let payloadText: string | undefined;
  if (input.payloadMode === 'hex' && input.payloadHex.trim() !== '') {
    const decoded = decodeReconHexPayload(input.payloadHex);
    if (!decoded.ok) return { ok: false, errorCode: 'invalid_payload' };
    if (decoded.byteLength > MAX_UDP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'invalid_payload' };
    }
    payloadHex = decoded.normalizedHex;
  } else if (input.payloadMode === 'text' && input.payloadText !== '') {
    const byteLength = utf8ByteLength(input.payloadText);
    if (byteLength > MAX_UDP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'invalid_payload' };
    }
    payloadText = input.payloadText;
  }

  const timeout = parseClampedInteger(
    input.timeoutMs,
    DEFAULT_UDP_TIMEOUT_MS,
    MIN_UDP_TIMEOUT_MS,
    MAX_UDP_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  const maxBytes = parseClampedInteger(
    input.maxBytes,
    DEFAULT_UDP_MAX_BYTES,
    MIN_UDP_MAX_BYTES,
    MAX_UDP_MAX_BYTES
  );
  if (maxBytes === null) return { ok: false, errorCode: 'invalid_max_bytes' };
  const request: ReconUDPProbeRequest = {
    host: host.host,
    port: port.port,
    expect_response: input.expectResponse,
    timeout_ms: timeout,
    max_bytes: maxBytes,
  };
  if (payloadHex !== undefined) request.payload_hex = payloadHex;
  if (payloadText !== undefined) request.payload_text = payloadText;
  return { ok: true, request };
}

export function buildTCPProbeRequest(
  input: TCPProbeFormInput
): ReconBuildResult<ReconTCPProbeRequest> {
  const host = normalizeReconHost(input.host);
  if (!host.ok) return { ok: false, errorCode: host.errorCode };
  const port = parsePortInput(input.port);
  if (!port.ok) return { ok: false, errorCode: port.errorCode };

  let payloadHex: string | undefined;
  let payloadText: string | undefined;
  if (input.payloadMode === 'hex' && input.payloadHex.trim() !== '') {
    const decoded = decodeReconHexPayload(input.payloadHex);
    if (!decoded.ok) return { ok: false, errorCode: 'invalid_payload' };
    if (decoded.byteLength > MAX_TCP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'invalid_payload' };
    }
    payloadHex = decoded.normalizedHex;
  } else if (input.payloadMode === 'text' && input.payloadText !== '') {
    if (utf8ByteLength(input.payloadText) > MAX_TCP_PAYLOAD_BYTES) {
      return { ok: false, errorCode: 'invalid_payload' };
    }
    payloadText = input.payloadText;
  }

  const timeout = parseClampedInteger(
    input.timeoutMs,
    DEFAULT_TCP_TIMEOUT_MS,
    MIN_TCP_TIMEOUT_MS,
    MAX_TCP_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  const maxBytes = parseClampedInteger(
    input.maxBytes,
    DEFAULT_TCP_MAX_BYTES,
    MIN_TCP_MAX_BYTES,
    MAX_TCP_MAX_BYTES
  );
  if (maxBytes === null) return { ok: false, errorCode: 'invalid_max_bytes' };
  const request: ReconTCPProbeRequest = {
    host: host.host,
    port: port.port,
    read_response: input.readResponse,
    timeout_ms: timeout,
    max_bytes: maxBytes,
  };
  if (payloadHex !== undefined) request.payload_hex = payloadHex;
  if (payloadText !== undefined) request.payload_text = payloadText;
  return { ok: true, request };
}

export function buildICMPProbeRequest(
  input: ICMPProbeFormInput
): ReconBuildResult<ReconICMPProbeRequest> {
  const host = normalizeReconHost(input.host);
  if (!host.ok) return { ok: false, errorCode: host.errorCode };
  const timeout = parseClampedInteger(
    input.timeoutMs,
    DEFAULT_ICMP_TIMEOUT_MS,
    MIN_ICMP_TIMEOUT_MS,
    MAX_ICMP_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  return {
    ok: true,
    request: { host: host.host, timeout_ms: timeout },
  };
}

export function buildHostPortProbeRequest(
  action: string,
  input: HostProbeFormInput
): ReconBuildResult<ReconHostPortRequest> {
  if (!(action in PROBE_DEFAULTS)) return { ok: false, errorCode: 'unknown_action' };
  const defaults = PROBE_DEFAULTS[action as HostProbeAction];
  const host = normalizeReconHost(input.host);
  if (!host.ok) return { ok: false, errorCode: host.errorCode };
  const port = parsePortInput(input.port, defaults.port);
  if (!port.ok) return { ok: false, errorCode: port.errorCode };
  const timeout = parseClampedInteger(
    input.timeoutMs,
    defaults.timeoutMs,
    MIN_PROBE_TIMEOUT_MS,
    MAX_PROBE_TIMEOUT_MS
  );
  if (timeout === null) return { ok: false, errorCode: 'invalid_timeout' };
  return {
    ok: true,
    request: { host: host.host, port: port.port, timeout_ms: timeout },
  };
}
