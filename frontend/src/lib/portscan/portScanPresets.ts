import type { I18nKey, TranslateFn } from '@/lib/i18n';
import type { RiskPortPreset } from '@/types';

export const MAX_PRESET_PORTS = 1024;
export const DEFAULT_SCAN_DEADLINE_MS = 15_000;
export const DEFAULT_COMMON_PORT_COUNT = 38;

const BUILTIN_CANONICAL_NAMES: Record<string, { canonical: string; labelKey: I18nKey }> = {
  database: { canonical: 'Database & Cache', labelKey: 'portscan.preset_database' },
  remote_access: { canonical: 'Remote Access', labelKey: 'portscan.preset_remote' },
  container_middleware: {
    canonical: 'Container & Middleware',
    labelKey: 'portscan.preset_container',
  },
  file_sharing: { canonical: 'File Sharing & RPC', labelKey: 'portscan.preset_file_sharing' },
  web_directory: { canonical: 'Web & Directory', labelKey: 'portscan.preset_web_directory' },
};

export function formatPresetDisplayName(preset: RiskPortPreset, t: TranslateFn): string {
  const builtin = BUILTIN_CANONICAL_NAMES[preset.id];
  if (preset.builtin && builtin && preset.name.trim() === builtin.canonical) {
    return t(builtin.labelKey);
  }
  return preset.name;
}

export interface ParsedPortsPreview {
  ports: number[];
  errorKey: 'invalid_token' | 'too_many' | null;
  invalidToken?: string;
}

export function parsePortsExprPreview(expr: string): ParsedPortsPreview {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { ports: [], errorKey: null };
  }
  const tokens = trimmed.split(/[,;\s]+/).filter(Boolean);
  const seen = new Set<number>();
  for (const tok of tokens) {
    const dashIdx = tok.indexOf('-');
    if (dashIdx >= 0) {
      const startStr = tok.slice(0, dashIdx).trim();
      const endStr = tok.slice(dashIdx + 1).trim();
      if (!/^\d+$/.test(startStr) || !/^\d+$/.test(endStr)) {
        return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
      }
      const start = Number.parseInt(startStr, 10);
      const end = Number.parseInt(endStr, 10);
      if (start < 1 || end > 65535 || start > end) {
        return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
      }
      if (seen.size + (end - start + 1) > MAX_PRESET_PORTS) {
        return { ports: [], errorKey: 'too_many' };
      }
      for (let p = start; p <= end; p++) {
        seen.add(p);
        if (seen.size > MAX_PRESET_PORTS) {
          return { ports: [], errorKey: 'too_many' };
        }
      }
      continue;
    }
    if (!/^\d+$/.test(tok)) {
      return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
    }
    const p = Number.parseInt(tok, 10);
    if (p < 1 || p > 65535) {
      return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
    }
    seen.add(p);
    if (seen.size > MAX_PRESET_PORTS) {
      return { ports: [], errorKey: 'too_many' };
    }
  }
  const ports = Array.from(seen).sort((a, b) => a - b);
  return { ports, errorKey: null };
}

export type ScanTargetError = 'empty' | 'invalid' | null;

const IPV4_RE =
  /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/;
const HOSTNAME_RE =
  /^(?=.{1,253}$)(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/;

export function validateScanTarget(raw: string): ScanTargetError {
  const trimmed = raw.trim();
  if (!trimmed) return 'empty';
  if (/[\s/?#@]/.test(trimmed) || trimmed.includes('://')) return 'invalid';

  if (trimmed.startsWith('[') && trimmed.endsWith(']')) {
    const inner = trimmed.slice(1, -1);
    return isLikelyIPv6(inner) ? null : 'invalid';
  }
  if (trimmed.includes(':')) {
    return isLikelyIPv6(trimmed) ? null : 'invalid';
  }
  if (IPV4_RE.test(trimmed)) return null;
  if (/^\d+(?:\.\d+)*$/.test(trimmed)) return 'invalid';
  return HOSTNAME_RE.test(trimmed) ? null : 'invalid';
}

function isLikelyIPv6(value: string): boolean {
  const cleaned = value.split('%')[0] ?? '';
  if (!cleaned || !cleaned.includes(':')) return false;
  if (cleaned.includes(':::')) return false;
  const parts = cleaned.split('::');
  if (parts.length > 2) return false;
  return /^[0-9a-fA-F:.]+$/.test(cleaned);
}

export interface EffectivePortSelection {
  count: number;
  exceedsLimit: boolean;
}

export function computeEffectivePortSelection(
  catalogPorts: readonly number[],
  includeCommon: boolean,
  customParsed: ParsedPortsPreview
): EffectivePortSelection {
  if (customParsed.errorKey === 'too_many') {
    return { count: MAX_PRESET_PORTS + 1, exceedsLimit: true };
  }
  if (customParsed.errorKey) {
    return { count: 0, exceedsLimit: false };
  }
  if (!includeCommon) {
    return {
      count: customParsed.ports.length,
      exceedsLimit: customParsed.ports.length > MAX_PRESET_PORTS,
    };
  }
  if (catalogPorts.length === 0) {
    const estimated = DEFAULT_COMMON_PORT_COUNT + customParsed.ports.length;
    return { count: estimated, exceedsLimit: estimated > MAX_PRESET_PORTS };
  }
  const merged = new Set<number>(catalogPorts);
  for (const p of customParsed.ports) {
    merged.add(p);
  }
  return { count: merged.size, exceedsLimit: merged.size > MAX_PRESET_PORTS };
}

function samePortSet(a: readonly number[], b: readonly number[]): boolean {
  if (a.length !== b.length) return false;
  const sortedA = [...a].sort((x, y) => x - y);
  const sortedB = [...b].sort((x, y) => x - y);
  for (let i = 0; i < sortedA.length; i++) {
    if (sortedA[i] !== sortedB[i]) return false;
  }
  return true;
}

export interface DeriveActivePresetOptions {
  includeCommon: boolean;
  portsExpr: string;
  customParsed: ParsedPortsPreview;
  criticalPorts: readonly number[];
  presets: readonly RiskPortPreset[];
}

export function deriveActivePresetId({
  includeCommon,
  portsExpr,
  customParsed,
  criticalPorts,
  presets,
}: DeriveActivePresetOptions): string | null {
  if (includeCommon && !portsExpr.trim()) {
    return '__all__';
  }
  if (includeCommon || customParsed.errorKey || customParsed.ports.length === 0) {
    return null;
  }
  if (criticalPorts.length > 0 && samePortSet(customParsed.ports, criticalPorts)) {
    return '__critical__';
  }
  for (const preset of presets) {
    if (preset.ports.length > 0 && samePortSet(customParsed.ports, preset.ports)) {
      return preset.id;
    }
  }
  return null;
}

export function estimateWorstCaseScanMs(
  portCount: number,
  timeoutMs: number,
  concurrency: number
): number {
  if (portCount <= 0 || !Number.isFinite(timeoutMs) || !Number.isFinite(concurrency)) {
    return 0;
  }
  const safeTimeout = Math.min(5000, Math.max(100, timeoutMs));
  const safeConc = Math.min(128, Math.max(1, concurrency));
  return Math.ceil(portCount / safeConc) * safeTimeout;
}

export function formatHostPort(ip: string, port: number): string {
  const host = ip.trim();
  const formattedHost = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  return `${formattedHost}:${port}`;
}

const HTTPS_LIKELY_PORTS = new Set([443, 8443, 9443, 4443, 10443]);

export function buildHttpUrlForPort(ip: string, port: number): string {
  const scheme = HTTPS_LIKELY_PORTS.has(port) ? 'https' : 'http';
  const host = ip.trim();
  const formattedHost = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  if ((scheme === 'http' && port === 80) || (scheme === 'https' && port === 443)) {
    return `${scheme}://${formattedHost}/`;
  }
  return `${scheme}://${formattedHost}:${port}/`;
}
