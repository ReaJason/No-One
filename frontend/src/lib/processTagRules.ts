import type { I18nKey, TranslateFn } from '@/lib/i18n';

export type ProcessTagCategory = 'hids' | 'suspicious' | 'runtime' | 'custom';

export type ProcessTagTone = 'danger' | 'warn' | 'info' | 'success' | 'purple' | 'neutral';

export interface ProcessTagRule {
  id: string;
  label: string;
  pattern: string;
  category: ProcessTagCategory;
  tone: ProcessTagTone;
  caseSensitive: boolean;
  enabled: boolean;
  builtin?: boolean;
}

export interface CompiledProcessTagRule {
  rule: ProcessTagRule;
  regex: RegExp;
}

export interface ProcessTagMatchTarget {
  name?: string;
  command?: string;
}

export const PROCESS_TAG_RULES_STORAGE_KEY = 'noone-process-tag-rules';

export const PROCESS_TAG_CATEGORIES: readonly ProcessTagCategory[] = [
  'hids',
  'suspicious',
  'runtime',
  'custom',
] as const;

export const PROCESS_TAG_TONES: readonly ProcessTagTone[] = [
  'danger',
  'warn',
  'info',
  'success',
  'purple',
  'neutral',
] as const;

const TONE_PRIORITY: Record<ProcessTagTone, number> = {
  danger: 0,
  warn: 1,
  info: 2,
  success: 3,
  purple: 4,
  neutral: 5,
};

export const DEFAULT_PROCESS_TAG_RULES: readonly ProcessTagRule[] = [
  {
    id: 'builtin-hids',
    label: 'HIDS / EDR',
    pattern:
      '(?:^|[\\s/\\\\])(?:AliYunDun\\w*|aegis|YDService|YDLive|BaradAgent|sgagent|tat_agent|titanagent|qaxsafe|edr_agent|edr_monitor|falcon-sensor|osqueryd|wazuh-agent|auditd|sysmon|cbdaemon|sentinelone|qualys-cloud-agent|clamd|rkhunter)(?:[\\s./\\\\]|$)',
    category: 'hids',
    tone: 'danger',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-suspicious',
    label: 'Suspicious',
    pattern:
      '(?:nc(?:at)?|socat)\\b.*(?:-e\\b|/bin/(?:ba)?sh)|/dev/tcp/|bash\\s+-i\\b|python[23]?\\s+-c\\s+.*(?:socket|pty)|xmrig|minerd|kinsing|kdevtmpfsi|(?:curl|wget)\\b.*\\|\\s*(?:ba)?sh\\b|(?:^|[\\s/\\\\])(?:\\./)?(?:frpc|frps|chisel|nps|npc|gost)(?:\\s|$)',
    category: 'suspicious',
    tone: 'warn',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-java',
    label: 'Java',
    pattern: '(?:^|[\\s/\\\\])java(?:\\.exe)?(?:\\s|$)',
    category: 'runtime',
    tone: 'info',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-php',
    label: 'PHP',
    pattern: '(?:^|[\\s/\\\\])php(?:[0-9.]+|-fpm|-cgi)?(?:\\.exe)?(?:\\s|$)',
    category: 'runtime',
    tone: 'purple',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-nodejs',
    label: 'Node.js',
    pattern: '(?:^|[\\s/\\\\])(?:node|nodejs|deno|bun)(?:\\.exe)?(?:\\s|$)',
    category: 'runtime',
    tone: 'success',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-python',
    label: 'Python',
    pattern: '(?:^|[\\s/\\\\])python(?:[23](?:\\.[0-9]+)?)?(?:\\.exe)?(?:\\s|$)',
    category: 'runtime',
    tone: 'info',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin-dotnet',
    label: '.NET',
    pattern: '(?:^|[\\s/\\\\])(?:dotnet|w3wp|iisexpress)(?:\\.exe)?(?:\\s|$)',
    category: 'runtime',
    tone: 'purple',
    caseSensitive: false,
    enabled: true,
    builtin: true,
  },
];

const BUILTIN_RULE_LABEL_KEYS: Record<string, { canonical: string; labelKey: I18nKey }> = {
  'builtin-suspicious': {
    canonical: 'Suspicious',
    labelKey: 'settings.proc_tags_builtin_suspicious',
  },
};

export function formatProcessTagRuleLabel(
  rule: Pick<ProcessTagRule, 'id' | 'label' | 'builtin'>,
  t: TranslateFn
): string {
  const builtin = BUILTIN_RULE_LABEL_KEYS[rule.id];
  if (rule.builtin !== false && builtin && rule.label.trim() === builtin.canonical) {
    return t(builtin.labelKey);
  }
  return rule.label;
}

export function cloneDefaultProcessTagRules(): ProcessTagRule[] {
  return DEFAULT_PROCESS_TAG_RULES.map((rule) => ({ ...rule }));
}

export function createProcessTagRuleId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `proc-tag-${crypto.randomUUID().slice(0, 8)}`;
  }
  return `proc-tag-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

export function validateProcessTagPattern(
  pattern: string,
  caseSensitive = false
): { valid: true; regex: RegExp } | { valid: false; error: string } {
  const trimmed = pattern.trim();
  if (!trimmed) {
    return { valid: false, error: 'empty_pattern' };
  }
  try {
    const regex = new RegExp(trimmed, caseSensitive ? '' : 'i');
    return { valid: true, regex };
  } catch (err) {
    return { valid: false, error: err instanceof Error ? err.message : String(err) };
  }
}

function isValidCategory(value: unknown): value is ProcessTagCategory {
  return value === 'hids' || value === 'suspicious' || value === 'runtime' || value === 'custom';
}

function isValidTone(value: unknown): value is ProcessTagTone {
  return (
    value === 'danger' ||
    value === 'warn' ||
    value === 'info' ||
    value === 'success' ||
    value === 'purple' ||
    value === 'neutral'
  );
}

export function normalizeProcessTagRules(raw: unknown): ProcessTagRule[] {
  if (!Array.isArray(raw)) {
    return cloneDefaultProcessTagRules();
  }
  const seen = new Set<string>();
  const out: ProcessTagRule[] = [];
  for (let i = 0; i < raw.length; i++) {
    const item = raw[i];
    if (!item || typeof item !== 'object') continue;
    const rec = item as Partial<ProcessTagRule>;
    const label = typeof rec.label === 'string' ? rec.label.trim() : '';
    const pattern = typeof rec.pattern === 'string' ? rec.pattern.trim() : '';
    if (!label || !pattern) continue;
    let id = typeof rec.id === 'string' ? rec.id.trim() : '';
    if (!id || seen.has(id)) {
      id = `proc-tag-${i + 1}`;
    }
    seen.add(id);
    out.push({
      id,
      label: label.slice(0, 40),
      pattern,
      category: isValidCategory(rec.category) ? rec.category : 'custom',
      tone: isValidTone(rec.tone) ? rec.tone : 'info',
      caseSensitive: Boolean(rec.caseSensitive),
      enabled: rec.enabled !== false,
      builtin: rec.builtin === true ? true : undefined,
    });
  }
  return out;
}

export function loadProcessTagRules(): ProcessTagRule[] {
  try {
    const raw = localStorage.getItem(PROCESS_TAG_RULES_STORAGE_KEY);
    if (raw === null) return cloneDefaultProcessTagRules();
    return normalizeProcessTagRules(JSON.parse(raw));
  } catch {
    return cloneDefaultProcessTagRules();
  }
}

export function saveProcessTagRules(rules: ProcessTagRule[]): ProcessTagRule[] {
  const normalized = normalizeProcessTagRules(rules);
  try {
    localStorage.setItem(PROCESS_TAG_RULES_STORAGE_KEY, JSON.stringify(normalized));
  } catch {
    // ignore storage errors
  }
  return normalized;
}

export function isDefaultProcessTagRules(rules: readonly ProcessTagRule[]): boolean {
  if (rules.length !== DEFAULT_PROCESS_TAG_RULES.length) return false;
  for (let i = 0; i < rules.length; i++) {
    const a = rules[i];
    const b = DEFAULT_PROCESS_TAG_RULES[i];
    if (
      a.id !== b.id ||
      a.label !== b.label ||
      a.pattern !== b.pattern ||
      a.category !== b.category ||
      a.tone !== b.tone ||
      a.caseSensitive !== b.caseSensitive ||
      a.enabled !== b.enabled
    ) {
      return false;
    }
  }
  return true;
}

export function compareProcessTagPriority(a: ProcessTagRule, b: ProcessTagRule): number {
  const pa = TONE_PRIORITY[a.tone] ?? 99;
  const pb = TONE_PRIORITY[b.tone] ?? 99;
  if (pa !== pb) return pa - pb;
  return a.label.localeCompare(b.label);
}

export function compileProcessTagRules(rules: readonly ProcessTagRule[]): CompiledProcessTagRule[] {
  const compiled: CompiledProcessTagRule[] = [];
  for (const rule of rules) {
    if (!rule.enabled) continue;
    const res = validateProcessTagPattern(rule.pattern, rule.caseSensitive);
    if (res.valid) {
      compiled.push({ rule, regex: res.regex });
    }
  }
  compiled.sort((a, b) => compareProcessTagPriority(a.rule, b.rule));
  return compiled;
}

export function buildProcessMatchText(target: ProcessTagMatchTarget): string {
  const name = target.name?.trim() || '';
  const cmd = target.command?.trim() || '';
  if (name && cmd && name !== cmd) {
    return `${name} ${cmd}`;
  }
  return cmd || name;
}

export function matchProcessTags(
  target: ProcessTagMatchTarget,
  compiledRules: readonly CompiledProcessTagRule[]
): ProcessTagRule[] {
  if (compiledRules.length === 0) return [];
  const haystack = buildProcessMatchText(target);
  if (!haystack) return [];
  const matched: ProcessTagRule[] = [];
  for (const entry of compiledRules) {
    if (entry.regex.test(haystack)) {
      matched.push(entry.rule);
    }
  }
  return matched;
}

export function processTagBadgeClass(tone: ProcessTagTone): string {
  switch (tone) {
    case 'danger':
      return 'border-destructive/40 bg-destructive/15 text-destructive';
    case 'warn':
      return 'border-status-warn/40 bg-status-warn/15 text-status-warn';
    case 'info':
      return 'border-primary/35 bg-primary/12 text-primary';
    case 'success':
      return 'border-status-ok/35 bg-status-ok/15 text-status-ok';
    case 'purple':
      return 'border-violet-500/35 bg-violet-500/12 text-violet-600 dark:text-violet-400';
    default:
      return 'border-border bg-muted/70 text-muted-foreground';
  }
}

export function processTagDotClass(tone: ProcessTagTone): string {
  switch (tone) {
    case 'danger':
      return 'bg-destructive';
    case 'warn':
      return 'bg-status-warn';
    case 'info':
      return 'bg-primary';
    case 'success':
      return 'bg-status-ok';
    case 'purple':
      return 'bg-violet-500';
    default:
      return 'bg-muted-foreground';
  }
}

export function processTagRowAccentClass(tags: readonly ProcessTagRule[]): string {
  if (tags.length === 0) return '';
  const topTone = tags[0].tone;
  if (topTone === 'danger') {
    return 'bg-destructive/[0.06] shadow-[inset_3px_0_0_var(--destructive)] hover:bg-destructive/[0.1]';
  }
  if (topTone === 'warn') {
    return 'bg-status-warn/[0.07] shadow-[inset_3px_0_0_var(--status-warn)] hover:bg-status-warn/[0.11]';
  }
  return '';
}
