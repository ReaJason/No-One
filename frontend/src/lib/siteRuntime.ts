import type { EndpointCapabilities, RuntimeType, SiteRuntimeInfo } from '@/types';

export interface SiteRuntimeDisplay {
  runtime: RuntimeType;
  label: string;
  version?: string;
  tooltip?: string;
}

interface SiteRuntimeInput {
  runtime: RuntimeType;
  runtime_info?: SiteRuntimeInfo | null;
  capabilities?: EndpointCapabilities | null;
}

const GENERIC_CONTAINER_NAMES = new Set([
  'unknown',
  'java',
  'dotnet',
  'node',
  'nodejs',
  'php',
  'asp',
]);

function normalizeVersion(runtime: RuntimeType, rawVersion: string): string {
  const raw = rawVersion.trim();
  if (!raw || raw.toLowerCase() === 'unknown') return '';

  if (runtime === 'nodejs') {
    return raw.replace(/^(?:node(?:\.js)?[\s/-]*|v)/i, '').trim();
  }

  if (runtime === 'java') {
    return raw.replace(/^(?:java|jdk|jre)[\s/-]*/i, '').trim();
  }

  if (runtime === 'php') {
    const cleaned = raw.replace(/^php[\s/-]*/i, '').trim();
    const match = /^(\d+\.\d+(?:\.\d+)?)/.exec(cleaned);
    return match ? match[1] : cleaned;
  }

  if (runtime === 'dotnet') {
    return raw.replace(/^(?:\.net|dotnet)\s*/i, '').trim();
  }

  if (runtime === 'asp') {
    const match = /(\d+\.\d+)/.exec(raw);
    return match ? match[1] : raw;
  }

  return raw;
}

function normalizeHostTag(raw?: string): string {
  const val = raw?.trim() ?? '';
  if (!val) return '';
  if (GENERIC_CONTAINER_NAMES.has(val.toLowerCase())) return '';
  return val;
}

function buildRuntimeTooltip(
  label: string,
  rawVersion: string,
  container: string,
  sapiOrHost: string
): string | undefined {
  const parts: string[] = [label];
  const pushDistinct = (value: string) => {
    const v = value.trim();
    if (!v || v.toLowerCase() === 'unknown') return;
    if (parts.some((p) => p === v || p.includes(v))) return;
    parts.push(v);
  };

  pushDistinct(rawVersion);
  pushDistinct(normalizeHostTag(container));
  pushDistinct(normalizeHostTag(sapiOrHost));

  return parts.length > 1 ? parts.join(' · ') : undefined;
}

export function resolveSiteRuntimeDisplay(
  site: SiteRuntimeInput,
  baseLabel: string
): SiteRuntimeDisplay {
  const info = site.runtime_info ?? undefined;
  const capRt = site.capabilities?.runtime;

  const rawVersion = info?.version?.trim() || capRt?.version?.trim() || '';
  const container = info?.container?.trim() || capRt?.container?.trim() || '';
  const sapiOrHost = info?.sapi_or_host?.trim() || '';

  const version = normalizeVersion(site.runtime, rawVersion);
  const label = version ? `${baseLabel} ${version}` : baseLabel;

  return {
    runtime: site.runtime,
    label,
    ...(version ? { version } : {}),
    tooltip: buildRuntimeTooltip(label, rawVersion, container, sapiOrHost),
  };
}
