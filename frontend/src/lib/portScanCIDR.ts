import type { PortScanCIDRReport, PortScanCIDRStatus, PortScanCIDRTask } from '@/types';
import { validateScanTarget } from './portScanPresets.ts';

export const MAX_CIDR_HOSTS = 256;

export type CIDRInputErrorCode = 'empty' | 'invalid_cidr' | 'cidr_too_large';

export type CIDRPreviewResult =
  | {
      ok: true;
      family: 'ipv4' | 'ipv6';
      network: string;
      prefix: number;
      hostCount: number;
      hosts: string[];
    }
  | {
      ok: false;
      errorCode: CIDRInputErrorCode;
    };

function parseIPv4Bytes(raw: string): Uint8Array | null {
  const parts = raw.split('.');
  if (parts.length !== 4) return null;
  const bytes = new Uint8Array(4);
  for (let i = 0; i < 4; i += 1) {
    const part = parts[i];
    if (!/^\d+$/.test(part)) return null;
    if (part.length > 1 && part.startsWith('0')) return null;
    const value = Number(part);
    if (!Number.isSafeInteger(value) || value < 0 || value > 255) return null;
    bytes[i] = value;
  }
  return bytes;
}

function formatIPv4(value: bigint): string {
  const num = Number(value & 0xffffffffn);
  return [
    String((num >>> 24) & 0xff),
    String((num >>> 16) & 0xff),
    String((num >>> 8) & 0xff),
    String(num & 0xff),
  ].join('.');
}

function parseIPv6Bytes(raw: string): Uint8Array | null {
  if (!raw || raw.includes('%') || /[\s/]/.test(raw)) return null;
  let work = raw;
  if (work.includes('.')) {
    const lastColon = work.lastIndexOf(':');
    if (lastColon < 0) return null;
    const v4 = parseIPv4Bytes(work.slice(lastColon + 1));
    if (!v4) return null;
    const high = ((v4[0] << 8) | v4[1]).toString(16);
    const low = ((v4[2] << 8) | v4[3]).toString(16);
    work = `${work.slice(0, lastColon + 1)}${high}:${low}`;
  }
  const doubleColon = work.indexOf('::');
  if (doubleColon !== -1 && work.indexOf('::', doubleColon + 2) !== -1) return null;
  let groups: number[] = [];
  if (doubleColon !== -1) {
    const leftRaw = work.slice(0, doubleColon);
    const rightRaw = work.slice(doubleColon + 2);
    const leftParts = leftRaw ? leftRaw.split(':') : [];
    const rightParts = rightRaw ? rightRaw.split(':') : [];
    if (leftParts.length + rightParts.length > 7) return null;
    const parseParts = (parts: string[]): number[] | null => {
      const out: number[] = [];
      for (const part of parts) {
        if (!/^[0-9a-fA-F]{1,4}$/.test(part)) return null;
        out.push(Number.parseInt(part, 16));
      }
      return out;
    };
    const left = parseParts(leftParts);
    const right = parseParts(rightParts);
    if (!left || !right) return null;
    const zeroCount = 8 - left.length - right.length;
    groups = [...left, ...Array.from({ length: zeroCount }, () => 0), ...right];
  } else {
    const parts = work.split(':');
    if (parts.length !== 8) return null;
    for (const part of parts) {
      if (!/^[0-9a-fA-F]{1,4}$/.test(part)) return null;
      groups.push(Number.parseInt(part, 16));
    }
  }
  if (groups.length !== 8) return null;
  const bytes = new Uint8Array(16);
  for (let i = 0; i < 8; i += 1) {
    bytes[i * 2] = (groups[i] >> 8) & 0xff;
    bytes[i * 2 + 1] = groups[i] & 0xff;
  }
  return bytes;
}

function formatIPv6(bytes: Uint8Array): string {
  const groups: number[] = [];
  for (let i = 0; i < 8; i += 1) {
    groups.push((bytes[i * 2] << 8) | bytes[i * 2 + 1]);
  }
  let bestStart = -1;
  let bestLen = 0;
  let runStart = -1;
  for (let i = 0; i <= 8; i += 1) {
    const isZero = i < 8 && groups[i] === 0;
    if (isZero && runStart < 0) runStart = i;
    if (!isZero && runStart >= 0) {
      const len = i - runStart;
      if (len >= 2 && len > bestLen) {
        bestStart = runStart;
        bestLen = len;
      }
      runStart = -1;
    }
  }
  if (bestStart < 0) {
    return groups.map((item) => item.toString(16)).join(':');
  }
  const left = groups
    .slice(0, bestStart)
    .map((item) => item.toString(16))
    .join(':');
  const right = groups
    .slice(bestStart + bestLen)
    .map((item) => item.toString(16))
    .join(':');
  return `${left}::${right}`;
}

function bytesToBigInt(bytes: Uint8Array): bigint {
  let value = 0n;
  for (const byte of bytes) {
    value = (value << 8n) | BigInt(byte);
  }
  return value;
}

function bigIntToIPv6Bytes(value: bigint): Uint8Array {
  const bytes = new Uint8Array(16);
  let remaining = value;
  for (let i = 15; i >= 0; i -= 1) {
    bytes[i] = Number(remaining & 0xffn);
    remaining >>= 8n;
  }
  return bytes;
}

function parsePrefix(raw: string, max: number): number | null {
  if (!/^\d{1,3}$/.test(raw)) return null;
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < 0 || value > max) return null;
  return value;
}

export function parseCIDRPreview(raw: string): CIDRPreviewResult {
  const trimmed = raw.trim();
  if (!trimmed) return { ok: false, errorCode: 'empty' };
  const slashIndex = trimmed.indexOf('/');
  if (slashIndex <= 0 || slashIndex !== trimmed.lastIndexOf('/')) {
    return { ok: false, errorCode: 'invalid_cidr' };
  }
  const addressPart = trimmed.slice(0, slashIndex);
  const prefixPart = trimmed.slice(slashIndex + 1);
  if (!addressPart || !prefixPart) return { ok: false, errorCode: 'invalid_cidr' };

  if (addressPart.includes(':')) {
    const bytes = parseIPv6Bytes(addressPart);
    if (!bytes) return { ok: false, errorCode: 'invalid_cidr' };
    const prefix = parsePrefix(prefixPart, 128);
    if (prefix === null) return { ok: false, errorCode: 'invalid_cidr' };
    const hostBits = 128 - prefix;
    if (hostBits > 8) return { ok: false, errorCode: 'cidr_too_large' };
    const network = new Uint8Array(16);
    for (let i = 0; i < 16; i += 1) {
      const bitsFromStart = i * 8;
      if (prefix <= bitsFromStart) {
        network[i] = 0;
      } else if (prefix < bitsFromStart + 8) {
        const keep = prefix - bitsFromStart;
        network[i] = bytes[i] & ((0xff << (8 - keep)) & 0xff);
      } else {
        network[i] = bytes[i];
      }
    }
    const hostCount = Number(1n << BigInt(hostBits));
    if (hostCount > MAX_CIDR_HOSTS) return { ok: false, errorCode: 'cidr_too_large' };
    const base = bytesToBigInt(network);
    const hosts: string[] = [];
    for (let i = 0; i < hostCount; i += 1) {
      hosts.push(formatIPv6(bigIntToIPv6Bytes(base + BigInt(i))));
    }
    return {
      ok: true,
      family: 'ipv6',
      network: `${formatIPv6(network)}/${prefix}`,
      prefix,
      hostCount,
      hosts,
    };
  }

  const ipBytes = parseIPv4Bytes(addressPart);
  if (!ipBytes) return { ok: false, errorCode: 'invalid_cidr' };
  const prefix = parsePrefix(prefixPart, 32);
  if (prefix === null) return { ok: false, errorCode: 'invalid_cidr' };
  const ipValue =
    BigInt(ipBytes[0]) * 16777216n +
    BigInt(ipBytes[1]) * 65536n +
    BigInt(ipBytes[2]) * 256n +
    BigInt(ipBytes[3]);
  const hostBits = 32 - prefix;
  const total = 1n << BigInt(hostBits);
  const network = prefix === 0 ? 0n : (ipValue >> BigInt(hostBits)) << BigInt(hostBits);
  let hostCount: bigint;
  let hostStart: bigint;
  if (prefix <= 30) {
    hostCount = total - 2n;
    hostStart = network + 1n;
  } else {
    hostCount = total;
    hostStart = network;
  }
  if (hostCount > BigInt(MAX_CIDR_HOSTS)) {
    return { ok: false, errorCode: 'cidr_too_large' };
  }
  const count = Number(hostCount);
  const hosts: string[] = [];
  for (let i = 0; i < count; i += 1) {
    hosts.push(formatIPv4(hostStart + BigInt(i)));
  }
  return {
    ok: true,
    family: 'ipv4',
    network: `${formatIPv4(network)}/${prefix}`,
    prefix,
    hostCount: count,
    hosts,
  };
}

export type UnifiedScanTargetResult =
  | {
      kind: 'empty';
      ok: false;
      errorCode: 'empty';
    }
  | {
      kind: 'single';
      ok: true;
      target: string;
    }
  | {
      kind: 'single';
      ok: false;
      errorCode: 'invalid_target';
    }
  | {
      kind: 'cidr';
      ok: true;
      cidr: Extract<CIDRPreviewResult, { ok: true }>;
    }
  | {
      kind: 'cidr';
      ok: false;
      errorCode: 'invalid_cidr' | 'cidr_too_large';
    };

export function parseUnifiedScanTarget(raw: string): UnifiedScanTargetResult {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { kind: 'empty', ok: false, errorCode: 'empty' };
  }
  if (trimmed.includes('://') || /[\s?#@]/.test(trimmed)) {
    return { kind: 'single', ok: false, errorCode: 'invalid_target' };
  }
  if (trimmed.includes('/')) {
    const preview = parseCIDRPreview(trimmed);
    if (preview.ok) {
      return { kind: 'cidr', ok: true, cidr: preview };
    }
    return {
      kind: 'cidr',
      ok: false,
      errorCode: preview.errorCode === 'cidr_too_large' ? 'cidr_too_large' : 'invalid_cidr',
    };
  }
  const singleErr = validateScanTarget(trimmed);
  if (singleErr === null) {
    return { kind: 'single', ok: true, target: trimmed };
  }
  return { kind: 'single', ok: false, errorCode: 'invalid_target' };
}

export interface PortScanCIDRSummary {
  cidr: string;
  network: string;
  hostCount: number;
  completedHosts: number;
  failedHosts: number;
  openHostCount: number;
  openPortCount: number;
  checkedPorts: number;
  totalPorts?: number;
  durationMs: number;
  enhanced: boolean;
  bannerCount: number;
  fingerprintCount: number;
  udpProbeCount: number;
  udpRespondedCount: number;
  status?: PortScanCIDRStatus;
  errorMessage?: string;
  taskId?: string;
}

export function isPortScanCIDRStatusActive(status: PortScanCIDRStatus): boolean {
  return status === 'queued' || status === 'running';
}

export function computeCIDRProgressPercent(completedHosts: number, hostCount: number): number {
  if (!Number.isFinite(completedHosts) || !Number.isFinite(hostCount) || hostCount <= 0) return 0;
  const raw = Math.round((completedHosts / hostCount) * 100);
  return Math.min(100, Math.max(0, raw));
}

function computeElapsedMs(startRaw: string, endRaw: string): number {
  const start = Date.parse(startRaw);
  const end = Date.parse(endRaw);
  if (!Number.isFinite(start) || !Number.isFinite(end)) return 0;
  return Math.max(0, end - start);
}

export function summarizePortScanCIDRTask(task: PortScanCIDRTask): PortScanCIDRSummary {
  const results = task.results ?? [];
  let failedHosts = 0;
  let bannerCount = 0;
  let fingerprintCount = 0;
  let udpProbeCount = 0;
  let udpRespondedCount = 0;
  let hasEnhancedResult = false;
  for (const result of results) {
    if (result.status && result.status !== 'ok') failedHosts += 1;
    bannerCount += result.banner_count ?? 0;
    fingerprintCount += result.fingerprint_count ?? 0;
    udpProbeCount += result.udp_probe_count ?? 0;
    udpRespondedCount += result.udp_responded_count ?? 0;
    if (result.enhanced) hasEnhancedResult = true;
  }
  if (task.status === 'failed' && results.length === 0) {
    failedHosts = task.host_count;
  }
  const request = task.request;
  const requestedEnhancement =
    Boolean(request?.grab_banners) ||
    Boolean(request?.fingerprint) ||
    (request?.udp_probe_ports?.length ?? 0) > 0;
  const endAt = task.finished_at || task.updated_at;
  return {
    cidr: task.cidr,
    network: task.network?.trim() || task.cidr,
    hostCount: task.host_count,
    completedHosts: task.completed_hosts,
    failedHosts,
    openHostCount: task.open_host_count,
    openPortCount: task.open_port_count,
    checkedPorts: task.checked_ports,
    totalPorts: task.total_ports,
    durationMs: computeElapsedMs(task.created_at, endAt),
    enhanced:
      requestedEnhancement ||
      hasEnhancedResult ||
      bannerCount > 0 ||
      fingerprintCount > 0 ||
      udpProbeCount > 0,
    bannerCount,
    fingerprintCount,
    udpProbeCount,
    udpRespondedCount,
    status: task.status,
    errorMessage: task.error_message,
    taskId: task.id,
  };
}

export function summarizePortScanCIDRReport(report: PortScanCIDRReport): PortScanCIDRSummary {
  return {
    cidr: report.cidr,
    network: report.network?.trim() || report.cidr,
    hostCount: report.host_count,
    completedHosts: report.completed_hosts,
    failedHosts: report.failed_hosts,
    openHostCount: report.open_host_count,
    openPortCount: report.open_port_count,
    checkedPorts: report.checked_ports,
    durationMs: report.duration_ms,
    enhanced:
      report.enhanced ||
      report.banner_count > 0 ||
      report.fingerprint_count > 0 ||
      report.udp_probe_count > 0,
    bannerCount: report.banner_count,
    fingerprintCount: report.fingerprint_count,
    udpProbeCount: report.udp_probe_count,
    udpRespondedCount: report.udp_responded_count,
    taskId: report.task_id,
  };
}
