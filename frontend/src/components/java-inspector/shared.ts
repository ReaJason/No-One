import { formatBytes } from '@/components/diagnostics/formatters';

export function asRecord(v: unknown): Record<string, unknown> {
  return v && typeof v === 'object' ? (v as Record<string, unknown>) : {};
}

export function asArray<T>(v: unknown): T[] {
  return Array.isArray(v) ? (v as T[]) : [];
}

export function asStr(v: unknown, fallback = ''): string {
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean' || typeof v === 'bigint') {
    return String(v);
  }
  return fallback;
}

export function formatNumBytes(raw: unknown): string {
  const n = Number(raw);
  if (!Number.isFinite(n) || n < 0) return asStr(raw, '-');
  return formatBytes(n);
}

export function formatContextRef(
  cr: string | { context_path?: string; type?: string; [key: string]: unknown }
): string {
  if (typeof cr === 'string') return cr;
  const ctxPath = cr.context_path ?? '';
  const kind = cr.type ?? '';
  if (ctxPath && kind) return `${ctxPath} (${kind})`;
  return ctxPath || kind || '-';
}

export function simpleClassName(fqcn: string): string {
  const trimmed = fqcn.trim();
  if (!trimmed) return '-';
  const idx = trimmed.lastIndexOf('.');
  return idx >= 0 ? trimmed.slice(idx + 1) : trimmed;
}
