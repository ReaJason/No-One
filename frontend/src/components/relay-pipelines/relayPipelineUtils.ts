import {
  RELAY_PIPELINE_VERSION,
  type RelayConditionOp,
  type RelayExtractFrom,
  type RelayExtractMode,
  type RelayInputFieldSpec,
  type RelayPipelineSpec,
  type RelayStepSpec,
  type RelayStepType,
  type RelayTransformOpName,
} from '@/types';

export const RELAY_STEP_TYPES: readonly RelayStepType[] = [
  'http_request',
  'extract',
  'transform',
  'set_var',
  'set_request',
];

export const RELAY_EXTRACT_FROMS: readonly RelayExtractFrom[] = [
  'last.body',
  'last.header',
  'last.cookie',
  'response.body',
  'response.header',
  'response.cookie',
  'cookie_jar',
  'var',
];

export const RELAY_EXTRACT_MODES: readonly RelayExtractMode[] = [
  'raw',
  'regex',
  'json_path',
  'html_attr',
  'html_meta',
  'cookie',
  'header',
];

export const RELAY_CONDITION_OPS: readonly RelayConditionOp[] = [
  'empty',
  'not_empty',
  'eq',
  'neq',
  'contains',
  'status_eq',
  'status_in',
];

export const RELAY_TRANSFORM_OPS: readonly RelayTransformOpName[] = [
  'trim',
  'lower',
  'upper',
  'url_decode',
  'url_encode',
  'html_unescape',
  'base64_encode',
  'base64_decode',
  'base64url_encode',
  'base64url_decode',
  'hex_encode',
  'hex_decode',
  'md5_hex',
  'sha1_hex',
  'sha256_hex',
  'hmac_sha256_hex',
  'hmac_sha256_base64',
  'replace',
  'regex_replace',
  'slice',
];

export const RELAY_HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'] as const;

function slugifyId(name: string): string {
  const base = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
  const suffix = Math.random().toString(36).slice(2, 6);
  return `relay-${base || 'custom'}-${suffix}`;
}

export function createBlankRelayPipeline(name: string, description = ''): RelayPipelineSpec {
  const trimmedName = name.trim();
  const trimmedDesc = description.trim();
  return {
    id: slugifyId(trimmedName),
    name: trimmedName,
    ...(trimmedDesc ? { description: trimmedDesc } : {}),
    version: RELAY_PIPELINE_VERSION,
    is_builtin: false,
    concurrency: 'serial',
    inputs: [],
    pre_request: [],
    post_response: [],
  };
}

export function cloneRelayPipeline(
  source: RelayPipelineSpec,
  name: string,
  description = ''
): RelayPipelineSpec {
  const cloned = JSON.parse(JSON.stringify(source)) as RelayPipelineSpec;
  const trimmedName = name.trim();
  const trimmedDesc = description.trim();
  delete cloned.spec_hash;
  delete cloned.created_at;
  delete cloned.updated_at;
  delete cloned.site_count;
  return {
    ...cloned,
    id: slugifyId(trimmedName),
    name: trimmedName,
    ...(trimmedDesc ? { description: trimmedDesc } : { description: undefined }),
    version: cloned.version || RELAY_PIPELINE_VERSION,
    is_builtin: false,
    concurrency: cloned.concurrency === 'independent' ? 'independent' : 'serial',
  };
}

export function suggestRelayCloneName(
  sourceName: string,
  copySuffix: string,
  existingNames: readonly string[]
): string {
  const used = new Set(existingNames.map((item) => item.trim().toLowerCase()));
  const base = `${sourceName.trim()} (${copySuffix})`;
  if (!used.has(base.toLowerCase())) return base;
  for (let i = 2; i < 100; i++) {
    const candidate = `${sourceName.trim()} (${copySuffix} ${i})`;
    if (!used.has(candidate.toLowerCase())) return candidate;
  }
  return `${sourceName.trim()} (${copySuffix} ${Date.now() % 1000})`;
}

export function nextStepId(existingSteps: readonly RelayStepSpec[], prefix = 'step'): string {
  const used = new Set(existingSteps.map((s) => s.id));
  for (let i = existingSteps.length + 1; i < existingSteps.length + 100; i++) {
    const candidate = `${prefix}_${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `${prefix}_${Date.now() % 10000}`;
}

export function createBlankStep(
  type: RelayStepType,
  existingSteps: readonly RelayStepSpec[],
  phase: 'pre_request' | 'post_response'
): RelayStepSpec {
  const id = nextStepId(existingSteps, phase === 'pre_request' ? 'pre' : 'post');
  switch (type) {
    case 'http_request':
      return {
        id,
        type,
        http_request: {
          method: 'GET',
          path: '/',
          expect_status: [200],
          inherit_site_headers: true,
        },
      };
    case 'extract':
      return {
        id,
        type,
        extract: {
          from: phase === 'post_response' ? 'response.body' : 'last.body',
          mode: 'regex',
          pattern: '',
          group: 1,
          save_to: 'token',
          scope: 'vars',
        },
      };
    case 'transform':
      return {
        id,
        type,
        transform: {
          input: '{{vars.token}}',
          ops: [{ op: 'trim' }],
          save_to: 'token',
          scope: 'vars',
        },
      };
    case 'set_var':
      return {
        id,
        type,
        set_var: {
          assignments: [{ scope: 'vars', name: 'token', value: '' }],
        },
      };
    case 'set_request':
      return {
        id,
        type,
        set_request: {
          headers: {},
        },
      };
  }
}

export function serializeRelayPipeline(spec: RelayPipelineSpec | null | undefined): string {
  if (!spec) return '';
  const clean: RelayPipelineSpec = {
    id: spec.id,
    name: spec.name,
    ...(spec.description ? { description: spec.description } : {}),
    version: spec.version || RELAY_PIPELINE_VERSION,
    is_builtin: spec.is_builtin,
    ...(spec.spec_hash ? { spec_hash: spec.spec_hash } : {}),
    concurrency: spec.concurrency === 'independent' ? 'independent' : 'serial',
    ...(spec.inputs && spec.inputs.length > 0 ? { inputs: spec.inputs } : {}),
    ...(spec.pre_request && spec.pre_request.length > 0 ? { pre_request: spec.pre_request } : {}),
    ...(spec.post_response && spec.post_response.length > 0
      ? { post_response: spec.post_response }
      : {}),
    ...(spec.retry_policy ? { retry_policy: spec.retry_policy } : {}),
  };
  return JSON.stringify(clean, null, 2);
}

export function parseRelayPipelineJSON(raw: string): RelayPipelineSpec {
  const parsed: unknown = JSON.parse(raw);
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('JSON must be an object');
  }
  const obj = parsed as Record<string, unknown>;
  if (typeof obj.name !== 'string' || !obj.name.trim()) {
    throw new Error('name is required');
  }
  const concurrency = obj.concurrency === 'independent' ? 'independent' : 'serial';
  if (
    obj.concurrency !== undefined &&
    obj.concurrency !== 'serial' &&
    obj.concurrency !== 'independent'
  ) {
    throw new Error('concurrency must be serial or independent');
  }
  if (obj.inputs !== undefined && !Array.isArray(obj.inputs)) {
    throw new Error('inputs must be an array');
  }
  if (obj.pre_request !== undefined && !Array.isArray(obj.pre_request)) {
    throw new Error('pre_request must be an array');
  }
  if (obj.post_response !== undefined && !Array.isArray(obj.post_response)) {
    throw new Error('post_response must be an array');
  }
  return {
    ...(obj as unknown as RelayPipelineSpec),
    id: typeof obj.id === 'string' ? obj.id : '',
    name: obj.name,
    version:
      typeof obj.version === 'number' && obj.version > 0 ? obj.version : RELAY_PIPELINE_VERSION,
    is_builtin: Boolean(obj.is_builtin),
    concurrency,
  };
}

export function parseIntCSV(raw: string): number[] {
  return raw
    .split(',')
    .map((part) => Number.parseInt(part.trim(), 10))
    .filter((num) => Number.isFinite(num) && num > 0);
}

export function formatIntCSV(values?: readonly number[]): string {
  if (!values || values.length === 0) return '';
  return values.join(', ');
}

export function parseStringCSV(raw: string): string[] {
  return raw
    .split(',')
    .map((part) => part.trim())
    .filter(Boolean);
}

export function formatStringCSV(values?: readonly string[]): string {
  if (!values || values.length === 0) return '';
  return values.join(', ');
}

export function resolveRelayInputVars(
  inputs: readonly RelayInputFieldSpec[] | undefined,
  existing?: Record<string, string>
): Record<string, string> {
  const out: Record<string, string> = {};
  if (existing) {
    for (const [k, v] of Object.entries(existing)) {
      if (k.trim()) out[k] = v;
    }
  }
  for (const field of inputs || []) {
    const key = field.key.trim();
    if (!key) continue;
    if (out[key] === undefined) {
      out[key] = field.default_value ?? '';
    }
  }
  return out;
}

export function filterRelayVarsForSubmit(
  inputs: readonly RelayInputFieldSpec[] | undefined,
  vars: Record<string, string>
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const field of inputs || []) {
    const key = field.key.trim();
    if (!key) continue;
    const raw = vars[key];
    const resolved = raw !== undefined && raw !== '' ? raw : field.default_value || '';
    if (resolved !== '') {
      out[key] = resolved;
    }
  }
  for (const [k, v] of Object.entries(vars)) {
    const trimmed = k.trim();
    if (!trimmed || out[trimmed] !== undefined) continue;
    if (v !== '') {
      out[trimmed] = v;
    }
  }
  return out;
}

export function findMissingRequiredRelayInputs(
  inputs: readonly RelayInputFieldSpec[] | undefined,
  vars: Record<string, string>
): RelayInputFieldSpec[] {
  const missing: RelayInputFieldSpec[] = [];
  for (const field of inputs || []) {
    if (!field.required) continue;
    const key = field.key.trim();
    if (!key) continue;
    const current = (vars[key] ?? field.default_value ?? '').trim();
    if (!current) {
      missing.push(field);
    }
  }
  return missing;
}
