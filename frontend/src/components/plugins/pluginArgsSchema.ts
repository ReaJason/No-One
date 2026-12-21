import type { PluginArgDefinition, PluginArgVisibility } from '@/types';

export type PluginArgValues = Record<string, string>;

export type PluginArgValidationCode =
  | 'required'
  | 'number'
  | 'integer'
  | 'minimum'
  | 'maximum'
  | 'invalid_option'
  | 'invalid_boolean';

export interface PluginArgValidationIssue {
  key: string;
  code: PluginArgValidationCode;
  limit?: number;
}

function conditionMatches(values: PluginArgValues, condition: PluginArgVisibility): boolean {
  const actual = (values[condition.key] ?? '').trim();
  if (condition.equals && condition.equals.length > 0) {
    const normalized = actual.toLowerCase();
    if (!condition.equals.some((item) => item.toLowerCase() === normalized)) return false;
  }
  if (condition.not_equals && condition.not_equals.length > 0) {
    const normalized = actual.toLowerCase();
    if (condition.not_equals.some((item) => item.toLowerCase() === normalized)) return false;
  }
  return true;
}

export function isPluginArgVisible(field: PluginArgDefinition, values: PluginArgValues): boolean {
  return (field.visible_when ?? []).every((condition) => conditionMatches(values, condition));
}

export function getVisiblePluginArgFields(
  schema: PluginArgDefinition[],
  values: PluginArgValues
): PluginArgDefinition[] {
  return schema.filter((field) => isPluginArgVisible(field, values));
}

export function initialPluginArgValues(schema: PluginArgDefinition[]): PluginArgValues {
  const values: PluginArgValues = {};
  for (const field of schema) {
    if (field.default !== undefined) {
      values[field.key] = field.default;
    } else if (field.type === 'boolean') {
      values[field.key] = '0';
    } else if (field.type === 'select') {
      values[field.key] = field.options?.[0]?.value ?? '';
    } else {
      values[field.key] = '';
    }
  }
  return values;
}

export function normalizePluginArgValues(
  schema: PluginArgDefinition[],
  values: PluginArgValues
): PluginArgValues {
  const normalized = { ...values };
  for (const field of schema) {
    if (field.type === 'boolean' && normalized[field.key] === undefined) {
      normalized[field.key] = '0';
    }
  }
  return normalized;
}

export function validatePluginArgValues(
  schema: PluginArgDefinition[],
  values: PluginArgValues
): PluginArgValidationIssue[] {
  const issues: PluginArgValidationIssue[] = [];
  for (const field of getVisiblePluginArgFields(schema, values)) {
    const raw = (values[field.key] ?? '').trim();
    if (raw === '') {
      if (field.required) issues.push({ key: field.key, code: 'required' });
      continue;
    }
    if (field.type === 'select') {
      if (!(field.options ?? []).some((option) => option.value === raw)) {
        issues.push({ key: field.key, code: 'invalid_option' });
      }
    } else if (field.type === 'boolean') {
      const normalized = raw.toLowerCase();
      if (!['1', '0', 'true', 'false'].includes(normalized)) {
        issues.push({ key: field.key, code: 'invalid_boolean' });
      }
    } else if (field.type === 'number') {
      const value = Number(raw);
      if (raw === '' || !Number.isFinite(value)) {
        issues.push({ key: field.key, code: 'number' });
        continue;
      }
      if (field.integer && !Number.isInteger(value)) {
        issues.push({ key: field.key, code: 'integer' });
      }
      if (field.minimum !== undefined && value < field.minimum) {
        issues.push({ key: field.key, code: 'minimum', limit: field.minimum });
      }
      if (field.maximum !== undefined && value > field.maximum) {
        issues.push({ key: field.key, code: 'maximum', limit: field.maximum });
      }
    }
  }
  return issues;
}

export function collectPluginArgValues(
  schema: PluginArgDefinition[],
  values: PluginArgValues
): Record<string, string> {
  const args: Record<string, string> = {};
  for (const field of getVisiblePluginArgFields(schema, values)) {
    const raw = values[field.key];
    if (raw === undefined) continue;
    const value = raw.trim();
    if (value === '') continue;
    args[field.key] = field.type === 'boolean' ? normalizeBoolean(value) : value;
  }
  return args;
}

function normalizeBoolean(raw: string): string {
  const normalized = raw.trim().toLowerCase();
  return normalized === '1' || normalized === 'true' ? '1' : '0';
}
