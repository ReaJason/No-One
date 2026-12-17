export interface ProxyPreset {
  id: string;
  name: string;
  url: string;
  builtin?: boolean;
}

export type ProxyPresetUrlError =
  | 'empty'
  | 'invalid_url'
  | 'unsupported_scheme'
  | 'has_credentials'
  | 'has_path_or_query';

export type ProxyPresetConflictField = 'name' | 'url';

export type ProxyPresetsSaveError =
  | 'quota_exceeded'
  | 'storage_unavailable'
  | 'invalid_data'
  | 'corrupted_storage';

export type ProxyPresetsLoadError =
  | 'invalid_json'
  | 'invalid_root'
  | 'partial_invalid'
  | 'storage_unavailable';

export interface ProxyPresetsLoadResult {
  presets: ProxyPreset[];
  error?: ProxyPresetsLoadError;
  invalidCount: number;
  corrupted: boolean;
}

export type SaveProxyPresetsResult =
  | { ok: true; presets: ProxyPreset[] }
  | { ok: false; error: ProxyPresetsSaveError };

export interface ProxyPresetDraftValues {
  name: string;
  url: string;
}

export type ProxyPresetEditReconcileResult =
  | {
      status: 'updated' | 'merged';
      preset: ProxyPreset;
      preservedRemoteFields: ProxyPresetConflictField[];
    }
  | {
      status: 'conflict';
      latest: ProxyPreset;
      conflictFields: ProxyPresetConflictField[];
      mergedDraft: ProxyPresetDraftValues;
    };

export const PROXY_PRESETS_STORAGE_KEY = 'noone-proxy-presets';

const SUPPORTED_PROXY_SCHEMES = new Set(['http:', 'https:', 'socks5:', 'socks5h:']);

export const DEFAULT_PROXY_PRESETS: readonly ProxyPreset[] = [
  { id: 'burp', name: 'Burp', url: 'http://127.0.0.1:8080', builtin: true },
  { id: 'proxyman', name: 'Proxyman', url: 'http://127.0.0.1:9090', builtin: true },
  { id: 'charles', name: 'Charles', url: 'http://127.0.0.1:8888', builtin: true },
  { id: 'yakit', name: 'Yakit', url: 'http://127.0.0.1:8083', builtin: true },
  { id: 'clash', name: 'Clash', url: 'http://127.0.0.1:7890', builtin: true },
  { id: 'socks5', name: 'SOCKS5', url: 'socks5://127.0.0.1:1080', builtin: true },
  { id: 'socks5h', name: 'SOCKS5h', url: 'socks5h://127.0.0.1:1080', builtin: true },
];

export function cloneDefaultProxyPresets(): ProxyPreset[] {
  return DEFAULT_PROXY_PRESETS.map((preset) => ({ ...preset }));
}

export function createProxyPresetId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `proxy-preset-${crypto.randomUUID().slice(0, 8)}`;
  }
  return `proxy-preset-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

export function normalizeProxyUrlKey(raw: string): string {
  return raw.trim().replace(/\/+$/, '').toLowerCase();
}

export function validateProxyPresetUrl(
  raw: string
): { valid: true; normalizedUrl: string } | { valid: false; error: ProxyPresetUrlError } {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { valid: false, error: 'empty' };
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { valid: false, error: 'invalid_url' };
  }
  const protocol = parsed.protocol.toLowerCase();
  if (!SUPPORTED_PROXY_SCHEMES.has(protocol)) {
    return { valid: false, error: 'unsupported_scheme' };
  }
  if (parsed.username || parsed.password || trimmed.includes('@')) {
    return { valid: false, error: 'has_credentials' };
  }
  if (!parsed.hostname) {
    return { valid: false, error: 'invalid_url' };
  }
  if ((parsed.pathname && parsed.pathname !== '/') || parsed.search || parsed.hash) {
    return { valid: false, error: 'has_path_or_query' };
  }
  return {
    valid: true,
    normalizedUrl: `${protocol}//${parsed.host}`,
  };
}

export function formatProxyPresetScheme(url: string): string {
  try {
    return new URL(url).protocol.replace(/:$/, '').toUpperCase();
  } catch {
    return 'PROXY';
  }
}

export function formatProxyPresetEndpointBadge(url: string): string {
  try {
    const parsed = new URL(url);
    const hostLower = parsed.hostname.toLowerCase();
    const isLoopback =
      hostLower === '127.0.0.1' || hostLower === 'localhost' || hostLower === '[::1]';
    if (isLoopback && parsed.port) {
      return `:${parsed.port}`;
    }
    return parsed.host || parsed.protocol.replace(/:$/, '');
  } catch {
    return url;
  }
}

export function parseProxyPresetsValue(raw: unknown): ProxyPresetsLoadResult {
  if (!Array.isArray(raw)) {
    return {
      presets: [],
      error: 'invalid_root',
      invalidCount: 0,
      corrupted: true,
    };
  }
  const seenIds = new Set<string>();
  const seenUrls = new Set<string>();
  const out: ProxyPreset[] = [];
  let invalidCount = 0;

  for (let i = 0; i < raw.length; i++) {
    const item = raw[i];
    if (!item || typeof item !== 'object' || Array.isArray(item)) {
      invalidCount += 1;
      continue;
    }
    const rec = item as Partial<ProxyPreset>;
    const id = typeof rec.id === 'string' ? rec.id.trim() : '';
    const name = typeof rec.name === 'string' ? rec.name.trim() : '';
    const urlInput = typeof rec.url === 'string' ? rec.url : '';
    if (!id || seenIds.has(id) || !name) {
      invalidCount += 1;
      continue;
    }
    const validated = validateProxyPresetUrl(urlInput);
    if (!validated.valid) {
      invalidCount += 1;
      continue;
    }
    const urlKey = normalizeProxyUrlKey(validated.normalizedUrl);
    if (seenUrls.has(urlKey)) {
      invalidCount += 1;
      continue;
    }
    seenIds.add(id);
    seenUrls.add(urlKey);
    out.push({
      id,
      name: name.slice(0, 40),
      url: validated.normalizedUrl,
      builtin: rec.builtin === true ? true : undefined,
    });
  }

  if (invalidCount > 0) {
    return {
      presets: out,
      error: 'partial_invalid',
      invalidCount,
      corrupted: true,
    };
  }
  return {
    presets: out,
    invalidCount: 0,
    corrupted: false,
  };
}

export function parseProxyPresetsPayload(raw: string): ProxyPresetsLoadResult {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return {
      presets: [],
      error: 'invalid_json',
      invalidCount: 0,
      corrupted: true,
    };
  }
  return parseProxyPresetsValue(parsed);
}

export function loadProxyPresets(): ProxyPresetsLoadResult {
  if (typeof localStorage === 'undefined') {
    return {
      presets: [],
      error: 'storage_unavailable',
      invalidCount: 0,
      corrupted: false,
    };
  }
  try {
    const raw = localStorage.getItem(PROXY_PRESETS_STORAGE_KEY);
    if (raw === null) {
      return {
        presets: cloneDefaultProxyPresets(),
        invalidCount: 0,
        corrupted: false,
      };
    }
    return parseProxyPresetsPayload(raw);
  } catch {
    return {
      presets: [],
      error: 'storage_unavailable',
      invalidCount: 0,
      corrupted: false,
    };
  }
}

export function readLatestProxyPresets(fallback: readonly ProxyPreset[]): ProxyPresetsLoadResult {
  if (typeof localStorage === 'undefined') {
    return {
      presets: [],
      error: 'storage_unavailable',
      invalidCount: 0,
      corrupted: false,
    };
  }
  try {
    const raw = localStorage.getItem(PROXY_PRESETS_STORAGE_KEY);
    if (raw === null) {
      return {
        presets: fallback.map((preset) => ({ ...preset })),
        invalidCount: 0,
        corrupted: false,
      };
    }
    return parseProxyPresetsPayload(raw);
  } catch {
    return {
      presets: [],
      error: 'storage_unavailable',
      invalidCount: 0,
      corrupted: false,
    };
  }
}

export function reconcileProxyPresetEdit(
  base: ProxyPreset,
  latest: ProxyPreset,
  local: ProxyPresetDraftValues
): ProxyPresetEditReconcileResult {
  const localName = local.name.trim().slice(0, 40);
  const localUrlKey = normalizeProxyUrlKey(local.url);
  const baseUrlKey = normalizeProxyUrlKey(base.url);
  const latestUrlKey = normalizeProxyUrlKey(latest.url);

  const localNameChanged = localName !== base.name;
  const remoteNameChanged = latest.name !== base.name;
  const localUrlChanged = localUrlKey !== baseUrlKey;
  const remoteUrlChanged = latestUrlKey !== baseUrlKey;

  const conflictFields: ProxyPresetConflictField[] = [];
  if (localNameChanged && remoteNameChanged && localName !== latest.name) {
    conflictFields.push('name');
  }
  if (localUrlChanged && remoteUrlChanged && localUrlKey !== latestUrlKey) {
    conflictFields.push('url');
  }

  const resolvedName = localNameChanged ? localName : latest.name;
  const resolvedUrl = localUrlChanged ? local.url : latest.url;

  if (conflictFields.length > 0) {
    return {
      status: 'conflict',
      latest: { ...latest },
      conflictFields,
      mergedDraft: {
        name: resolvedName,
        url: resolvedUrl,
      },
    };
  }

  const preservedRemoteFields: ProxyPresetConflictField[] = [];
  if (remoteNameChanged && !localNameChanged) {
    preservedRemoteFields.push('name');
  }
  if (remoteUrlChanged && !localUrlChanged) {
    preservedRemoteFields.push('url');
  }

  return {
    status: preservedRemoteFields.length > 0 ? 'merged' : 'updated',
    preset: {
      id: latest.id,
      name: resolvedName,
      url: resolvedUrl,
      builtin: latest.builtin,
    },
    preservedRemoteFields,
  };
}

function classifyStorageWriteError(err: unknown): ProxyPresetsSaveError {
  if (err && typeof err === 'object') {
    const rec = err as { name?: unknown; code?: unknown };
    if (
      rec.name === 'QuotaExceededError' ||
      rec.name === 'NS_ERROR_DOM_QUOTA_REACHED' ||
      rec.code === 22 ||
      rec.code === 1014
    ) {
      return 'quota_exceeded';
    }
  }
  return 'storage_unavailable';
}

export function saveProxyPresets(presets: ProxyPreset[]): SaveProxyPresetsResult {
  const validated = parseProxyPresetsValue(presets);
  if (validated.error) {
    return { ok: false, error: 'invalid_data' };
  }
  if (typeof localStorage === 'undefined') {
    return { ok: false, error: 'storage_unavailable' };
  }
  try {
    localStorage.setItem(PROXY_PRESETS_STORAGE_KEY, JSON.stringify(validated.presets));
    return { ok: true, presets: validated.presets };
  } catch (err) {
    return { ok: false, error: classifyStorageWriteError(err) };
  }
}

export function isDefaultProxyPresets(presets: readonly ProxyPreset[]): boolean {
  if (presets.length !== DEFAULT_PROXY_PRESETS.length) return false;
  for (let i = 0; i < presets.length; i++) {
    const a = presets[i];
    const b = DEFAULT_PROXY_PRESETS[i];
    if (a.id !== b.id || a.name !== b.name || a.url !== b.url) {
      return false;
    }
  }
  return true;
}

export function findMatchingProxyPreset(
  value: string,
  presets: readonly ProxyPreset[] = DEFAULT_PROXY_PRESETS
): ProxyPreset | null {
  const normalized = normalizeProxyUrlKey(value);
  if (!normalized) return null;
  return presets.find((preset) => normalizeProxyUrlKey(preset.url) === normalized) ?? null;
}
