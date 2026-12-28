export type NormalizedOsFamily = '' | 'darwin' | 'windows' | 'linux';
export type NormalizedArch = '' | 'aarch64' | 'x86_64' | 'x86';
export type NormalizedBitness = '' | '64' | '32';

export function normalizeOsFamily(raw: string | null | undefined): NormalizedOsFamily {
  const osLower = (raw ?? '').toLowerCase();
  if (osLower.includes('mac') || osLower.includes('darwin') || osLower.includes('os x')) {
    return 'darwin';
  }
  if (osLower.includes('win')) {
    return 'windows';
  }
  if (osLower.includes('linux')) {
    return 'linux';
  }
  return '';
}

export function normalizeArch(raw: string | null | undefined): NormalizedArch {
  const archLower = (raw ?? '').toLowerCase();
  if (archLower.includes('arm64') || archLower.includes('aarch64')) {
    return 'aarch64';
  }
  if (archLower.includes('64') || archLower.includes('amd64')) {
    return 'x86_64';
  }
  if (archLower.includes('86')) {
    return 'x86';
  }
  return '';
}

export function normalizeBitness(input: {
  explicitBits?: string | null;
  runtimeBitness?: number | null;
  normalizedArch?: NormalizedArch;
}): NormalizedBitness {
  if (input.explicitBits === '64' || input.explicitBits === '32') {
    return input.explicitBits;
  }
  if (input.runtimeBitness === 64) {
    return '64';
  }
  if (input.runtimeBitness === 32) {
    return '32';
  }
  if (input.normalizedArch === 'aarch64' || input.normalizedArch === 'x86_64') {
    return '64';
  }
  if (input.normalizedArch === 'x86') {
    return '32';
  }
  return '';
}

export function parseExecQueryParams<TPanel extends string>(
  search: string,
  normalizePanel: (raw?: string | null) => { panel: TPanel; subAction?: string }
): {
  panel: TPanel;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const { panel, subAction } = normalizePanel(params.get('panel'));
  const rawAction = params.get('action')?.trim();
  const action = rawAction || subAction;
  return action ? { panel, action } : { panel };
}

export function bytesToBase64(bytes: Uint8Array): string {
  let bin = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export function parseExecIdList(raw: string, existing?: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const pushToken = (tok: string) => {
    const trimmed = tok.trim();
    if (!trimmed || seen.has(trimmed)) return;
    seen.add(trimmed);
    out.push(trimmed);
  };
  if (existing) {
    for (const item of existing) {
      for (const tok of item.split(/[,\r\n]+/)) {
        pushToken(tok);
      }
    }
  }
  if (raw.trim()) {
    for (const tok of raw.split(/[,\r\n]+/)) {
      pushToken(tok);
    }
  }
  return out;
}

export function parseExecParams(raw: string): {
  params: Record<string, string>;
  error?: string;
} {
  const trimmed = raw.trim();
  if (!trimmed) return { params: {} };
  if (trimmed.startsWith('{')) {
    try {
      const parsed: unknown = JSON.parse(trimmed);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return { params: {}, error: 'invalid_json_object' };
      }
      const out: Record<string, string> = {};
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        if (!k.trim()) continue;
        if (v === null || v === undefined) {
          out[k] = '';
        } else if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') {
          out[k] = String(v);
        } else {
          out[k] = JSON.stringify(v);
        }
      }
      return { params: out };
    } catch {
      return { params: {}, error: 'invalid_json' };
    }
  }
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const clean = line.trim();
    if (!clean) continue;
    const eq = clean.indexOf('=');
    if (eq <= 0) continue;
    out[clean.slice(0, eq).trim()] = clean.slice(eq + 1).trim();
  }
  return { params: out };
}

export function asString(value: unknown, fallback = ''): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return fallback;
}

export function asStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.map((v) => asString(v)).filter((v) => v.length > 0);
}

export function formatParamsForEditor(raw: unknown): string {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return '';
  const entries = Object.entries(raw as Record<string, unknown>);
  if (entries.length === 0) return '';
  return entries.map(([k, v]) => `${k}=${asString(v)}`).join('\n');
}

export function isHexLike(raw: string): boolean {
  const clean = raw.replace(/^0x/i, '').replace(/\s+/g, '');
  return clean.length > 0 && clean.length % 2 === 0 && /^[0-9a-fA-F]+$/.test(clean);
}

export interface InlinePayloadFields {
  payload_path: string | undefined;
  payload_hex: string | undefined;
  payload_b64: string | undefined;
}

export function buildInlinePayloadRequest(
  payloadPath: string,
  payloadRaw: string
): InlinePayloadFields {
  const path = payloadPath.trim();
  const raw = payloadRaw.trim();
  if (path) {
    return { payload_path: path, payload_hex: undefined, payload_b64: undefined };
  }
  return isHexLike(raw)
    ? { payload_path: undefined, payload_hex: raw, payload_b64: undefined }
    : { payload_path: undefined, payload_hex: undefined, payload_b64: raw };
}
