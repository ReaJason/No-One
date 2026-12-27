import type { I18nKey, TranslateFn } from '../i18n.tsx';
import type { LocaleMode as Locale } from '../locale.ts';
import type { ProcessTagTone } from './processTagRules.ts';
import {
  KEY_SIGNATURE_CATEGORIES,
  PROCESS_CMD_KEYWORDS,
  PROCESS_SIGNATURES,
  SIGNATURE_CATEGORIES,
  type ProcessCmdKeywordRecord,
  type ProcessSignatureRecord,
  type SignatureCategory,
  type SignatureOS,
} from './processSignaturesData.ts';

export {
  KEY_SIGNATURE_CATEGORIES,
  PROCESS_CMD_KEYWORDS,
  PROCESS_SIGNATURES,
  SIGNATURE_CATEGORIES,
  type ProcessCmdKeywordRecord,
  type ProcessSignatureRecord,
  type SignatureCategory,
  type SignatureOS,
};

export type SignaturePlatform = 'w' | 'l' | null;

export type SignatureMatchType = 'exact' | 'prefix' | 'truncated';

export type HeuristicCode = 'non_ascii' | 'double_ext' | 'typosquat' | 'suspect_path' | 'unc_path';

export type HeuristicSeverity = 'high' | 'warn';

export type SuspectPathKind =
  | 'user_temp'
  | 'sys_temp'
  | 'temp'
  | 'tmp'
  | 'downloads'
  | 'public'
  | 'linux_tmp'
  | 'dev_shm'
  | 'var_tmp'
  | 'run_shm';

export interface ProcessHeuristicFlag {
  code: HeuristicCode;
  severity: HeuristicSeverity;
  target?: string;
  pathKind?: SuspectPathKind;
}

export interface ProcessSignatureTarget {
  name?: string;
  command?: string;
}

export interface ProcessIdentification {
  rawName: string;
  normalizedName: string;
  signature: ProcessSignatureRecord | null;
  matchType: SignatureMatchType | null;
  cmdKeywords: ProcessCmdKeywordRecord[];
  heuristics: ProcessHeuristicFlag[];
}

export interface CategoryFindingItem {
  signature?: ProcessSignatureRecord;
  cmdKeyword?: ProcessCmdKeywordRecord;
  cat: SignatureCategory;
  name: string;
  nameEn: string;
  vendor: string;
  vendorEn: string;
  processName: string;
  count: number;
}

export type HostClueCode = 'domain' | 'rdp' | 'winrm' | 'vm_guest' | 'vm_host';

export interface ProcessListAnalysis {
  platform: SignaturePlatform;
  totalCount: number;
  identifiedCount: number;
  suspiciousCount: number;
  keyFindings: Partial<Record<SignatureCategory, CategoryFindingItem[]>>;
  hostClues: HostClueCode[];
}

interface PrefixEntry {
  token: string;
  sig: ProcessSignatureRecord;
}

interface TruncationEntry {
  token: string;
  sig: ProcessSignatureRecord;
}

interface SignatureIndex {
  exact: Map<string, ProcessSignatureRecord[]>;
  prefix: PrefixEntry[];
  truncation: TruncationEntry[];
}

let cachedIndex: SignatureIndex | null = null;

function getSignatureIndex(): SignatureIndex {
  if (cachedIndex) return cachedIndex;

  const exact = new Map<string, ProcessSignatureRecord[]>();
  const prefix: PrefixEntry[] = [];
  const truncation: TruncationEntry[] = [];

  for (const sig of PROCESS_SIGNATURES) {
    for (const token of sig.match) {
      const bucket = exact.get(token);
      if (bucket) {
        bucket.push(sig);
      } else {
        exact.set(token, [sig]);
      }

      if (sig.prefix) {
        prefix.push({ token, sig });
      }
      if (token.length > 16) {
        truncation.push({ token, sig });
      }
    }
  }

  prefix.sort((a, b) => b.token.length - a.token.length);
  truncation.sort((a, b) => a.token.length - b.token.length);

  cachedIndex = { exact, prefix, truncation };
  return cachedIndex;
}

const CRITICAL_PROCESSES: Readonly<Record<'w' | 'l', readonly string[]>> = {
  w: [
    'svchost',
    'lsass',
    'csrss',
    'services',
    'winlogon',
    'wininit',
    'smss',
    'explorer',
    'dwm',
    'spoolsv',
    'taskhostw',
    'runtimebroker',
    'searchindexer',
    'conhost',
    'fontdrvhost',
    'ctfmon',
    'securityhealthservice',
    'msmpeng',
    'wmiprvse',
    'dllhost',
    'sihost',
    'userinit',
    'taskmgr',
  ],
  l: [
    'systemd',
    'init',
    'sshd',
    'cron',
    'crond',
    'kthreadd',
    'bash',
    'sh',
    'nginx',
    'apache2',
    'httpd',
    'mysqld',
    'postgres',
    'redis-server',
    'containerd',
    'dockerd',
    'kubelet',
    'polkitd',
    'rsyslogd',
    'sudo',
    'su',
  ],
};

const SUSPECT_PATH_RULES: readonly { regex: RegExp; kind: SuspectPathKind }[] = [
  { regex: /\\appdata\\local\\temp(?:\\|$)/i, kind: 'user_temp' },
  { regex: /\\windows\\temp(?:\\|$)/i, kind: 'sys_temp' },
  { regex: /\\temp\\/i, kind: 'temp' },
  { regex: /\\tmp\\/i, kind: 'tmp' },
  { regex: /\\downloads\\/i, kind: 'downloads' },
  { regex: /\\users\\public\\/i, kind: 'public' },
  { regex: /(?:^|[\s"'=])\/tmp\//i, kind: 'linux_tmp' },
  { regex: /(?:^|[\s"'=])\/dev\/shm(?:\/|$)/i, kind: 'dev_shm' },
  { regex: /(?:^|[\s"'=])\/var\/tmp(?:\/|$)/i, kind: 'var_tmp' },
  { regex: /(?:^|[\s"'=])\/run\/shm(?:\/|$)/i, kind: 'run_shm' },
];

const DOUBLE_EXT_RE =
  /(?:\.(?:pdf|doc|docx|xls|xlsx|ppt|pptx|txt|jpg|jpeg|png|zip|rar)\s*\.(?:exe|scr|com|bat|cmd|pif)$|\.(?:exe|scr|com)\s*\.(?:exe|scr|com)$)/i;

const UNC_PATH_RE = /(?:^|[\s"'])\\\\[^\\\s"']+[\\/][^\\\s"']+/;

const DOMAIN_CLUE_PROCS = new Set(['ccmexec', 'sssd', 'winbindd', 'krb5kdc', 'kadmind']);
const RDP_CLUE_PROCS = new Set([
  'rdpclip',
  'rdpinit',
  'xrdp',
  'termservice',
  'sessionenv',
  'umrdpservice',
]);
const WINRM_CLUE_PROCS = new Set(['wsmprovhost']);
const VM_GUEST_PROCS = new Set(['vmtoolsd', 'vmtools', 'qemu-ga', 'vboxservice', 'vboxsvc']);
const VM_HOST_PROCS = new Set(['vmware-vmx', 'vmwp', 'vmms', 'libvirtd', 'qemu-system']);

export function resolveSignaturePlatform(osHint?: string): SignaturePlatform {
  const s = (osHint ?? '').trim().toLowerCase();
  if (!s) return null;
  if (s.includes('win')) return 'w';
  if (s.includes('linux') || s.includes('unix') || s.includes('darwin') || s.includes('mac')) {
    return 'l';
  }
  return null;
}

export function cleanProcessName(raw: string): string {
  let s = raw.trim();
  s = s
    .replace(/^["'`]+/, '')
    .replace(/["'`]+$/, '')
    .trim();
  if (!s || /^n\s*\/\s*a$/i.test(s)) return '';

  const kernelThread = s.match(/^\[([^\]]+)\]$/);
  if (kernelThread) {
    s = kernelThread[1];
  } else {
    const parts = s.split(/[\\/]/);
    s = parts[parts.length - 1]?.trim() ?? '';
  }

  s = s.replace(/\s*\(\d+\)\s*$/, '').trim();
  const parenWrapped = s.match(/^\(([^()]+)\)$/);
  if (parenWrapped) {
    s = parenWrapped[1].trim();
  }
  s = s.replace(/[:：]+$/, '').trim();
  s = s.replace(/^[-!]+/, '').trim();
  return s;
}

export function normalizeProcessName(raw: string): string {
  return cleanProcessName(raw)
    .toLowerCase()
    .replace(/(?:\.(?:exe|scr|com))+$/, '')
    .replace(/\.(?:ex|e)$/, '')
    .replace(/\.+$/, '')
    .replace(/\s+/g, ' ')
    .trim();
}

export function extractProcessNameFromCommand(command: string): string {
  const trimmed = command.trim();
  if (!trimmed) return '';

  if (trimmed.startsWith('"') || trimmed.startsWith("'")) {
    const quote = trimmed[0];
    const closeIdx = trimmed.indexOf(quote, 1);
    if (closeIdx > 1) {
      return cleanProcessName(trimmed.slice(1, closeIdx));
    }
  }

  // Handle unquoted Windows paths containing spaces up to the executable extension.
  const winExeMatch = trimmed.match(
    /^(?:[A-Za-z]:\\|\\\\)[^\r\n]*?\.(?:exe|scr|com|bat|cmd)(?=\s|$)/i
  );
  if (winExeMatch) {
    return cleanProcessName(winExeMatch[0]);
  }

  const firstToken = trimmed.split(/\s+/)[0] ?? '';
  return cleanProcessName(firstToken);
}

function osMatches(sigOs: SignatureOS, platform: SignaturePlatform): boolean {
  if (sigOs === 'b' || platform === null) return true;
  return sigOs === platform;
}

export function matchProcessSignature(
  normalizedName: string,
  platform: SignaturePlatform
): { signature: ProcessSignatureRecord; matchType: SignatureMatchType } | null {
  if (!normalizedName) return null;
  const index = getSignatureIndex();

  // 1) Exact match
  const exactBucket = index.exact.get(normalizedName);
  if (exactBucket) {
    for (const sig of exactBucket) {
      if (osMatches(sig.os, platform)) {
        return { signature: sig, matchType: 'exact' };
      }
    }
  }

  // 2) Longest prefix match (prefix list is pre-sorted by token length descending)
  for (const entry of index.prefix) {
    if (!osMatches(entry.sig.os, platform)) continue;
    if (normalizedName.startsWith(entry.token)) {
      return { signature: entry.sig, matchType: 'prefix' };
    }
  }

  // 3) Truncated long process name tolerance (e.g. Windows tasklist 25-char truncation)
  if (normalizedName.length >= 16) {
    for (const entry of index.truncation) {
      if (normalizedName.length >= entry.token.length) continue;
      if (!osMatches(entry.sig.os, platform)) continue;
      if (entry.token.startsWith(normalizedName)) {
        return { signature: entry.sig, matchType: 'truncated' };
      }
    }
  }

  return null;
}

export function matchProcessCmdKeywords(command: string): ProcessCmdKeywordRecord[] {
  const lower = command.trim().toLowerCase();
  if (!lower) return [];

  const matched: ProcessCmdKeywordRecord[] = [];
  for (const kw of PROCESS_CMD_KEYWORDS) {
    for (const needle of kw.keywords) {
      if (lower.includes(needle)) {
        matched.push(kw);
        break;
      }
    }
  }
  return matched;
}

export function damerauEditDistance(a: string, b: string): number {
  const al = a.length;
  const bl = b.length;
  if (Math.abs(al - bl) > 2) return 99;

  const d: number[][] = Array.from({ length: al + 1 }, (_, i) => {
    const row = Array.from<number>({ length: bl + 1 }).fill(0);
    row[0] = i;
    return row;
  });
  for (let j = 0; j <= bl; j++) {
    d[0][j] = j;
  }

  for (let i = 1; i <= al; i++) {
    for (let j = 1; j <= bl; j++) {
      const cost = a.charCodeAt(i - 1) === b.charCodeAt(j - 1) ? 0 : 1;
      let val = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + cost);
      if (
        i > 1 &&
        j > 1 &&
        a.charCodeAt(i - 1) === b.charCodeAt(j - 2) &&
        a.charCodeAt(i - 2) === b.charCodeAt(j - 1)
      ) {
        val = Math.min(val, d[i - 2][j - 2] + 1);
      }
      d[i][j] = val;
    }
  }
  return d[al][bl];
}

function hasNonAscii(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    if (value.charCodeAt(i) > 0x7f) return true;
  }
  return false;
}

export function detectProcessHeuristics(
  rawName: string,
  normalizedName: string,
  command: string,
  matchedSignature: ProcessSignatureRecord | null,
  platform: SignaturePlatform
): ProcessHeuristicFlag[] {
  const flags: ProcessHeuristicFlag[] = [];

  if (rawName && hasNonAscii(rawName)) {
    flags.push({ code: 'non_ascii', severity: 'high' });
  }

  if (rawName && DOUBLE_EXT_RE.test(rawName)) {
    flags.push({ code: 'double_ext', severity: 'high' });
  }

  if (!matchedSignature && normalizedName.length >= 4 && !normalizedName.includes('/')) {
    const critLists: readonly string[] =
      platform === 'w'
        ? CRITICAL_PROCESSES.w
        : platform === 'l'
          ? CRITICAL_PROCESSES.l
          : [...CRITICAL_PROCESSES.w, ...CRITICAL_PROCESSES.l];

    for (const crit of critLists) {
      if (normalizedName === crit) break;
      if (damerauEditDistance(normalizedName, crit) <= 1) {
        flags.push({ code: 'typosquat', severity: 'high', target: crit });
        break;
      }
    }
  }

  const trimmedCmd = command.trim();
  if (trimmedCmd) {
    for (const rule of SUSPECT_PATH_RULES) {
      if (rule.regex.test(trimmedCmd)) {
        flags.push({ code: 'suspect_path', severity: 'warn', pathKind: rule.kind });
        break;
      }
    }
    if (UNC_PATH_RE.test(trimmedCmd)) {
      flags.push({ code: 'unc_path', severity: 'warn' });
    }
  }

  return flags;
}

export function identifyProcess(
  target: ProcessSignatureTarget,
  osHint?: string
): ProcessIdentification {
  const platform = resolveSignaturePlatform(osHint);
  const command = target.command?.trim() ?? '';
  const explicitName = target.name?.trim() ?? '';
  const rawName = explicitName
    ? cleanProcessName(explicitName)
    : extractProcessNameFromCommand(command);
  const normalizedName = normalizeProcessName(rawName);

  const sigMatch = matchProcessSignature(normalizedName, platform);
  const cmdKeywords = matchProcessCmdKeywords(command);
  const heuristics = detectProcessHeuristics(
    rawName,
    normalizedName,
    command,
    sigMatch?.signature ?? null,
    platform
  );

  return {
    rawName,
    normalizedName,
    signature: sigMatch?.signature ?? null,
    matchType: sigMatch?.matchType ?? null,
    cmdKeywords,
    heuristics,
  };
}

export function analyzeProcessList(
  processes: readonly ProcessSignatureTarget[],
  osHint?: string
): {
  identifications: ProcessIdentification[];
  analysis: ProcessListAnalysis;
} {
  const platform = resolveSignaturePlatform(osHint);
  const identifications: ProcessIdentification[] = [];
  const keyFindings: Partial<Record<SignatureCategory, CategoryFindingItem[]>> = {};
  const findingIndex = new Map<string, CategoryFindingItem>();
  const keyCatSet = new Set<SignatureCategory>(KEY_SIGNATURE_CATEGORIES);
  const normSet = new Set<string>();

  let identifiedCount = 0;
  let suspiciousCount = 0;

  function recordFinding(
    cat: SignatureCategory,
    key: string,
    factory: () => CategoryFindingItem
  ): void {
    if (!keyCatSet.has(cat)) return;
    const existing = findingIndex.get(key);
    if (existing) {
      existing.count++;
      return;
    }
    const item = factory();
    findingIndex.set(key, item);
    const list = keyFindings[cat];
    if (list) {
      list.push(item);
    } else {
      keyFindings[cat] = [item];
    }
  }

  for (const proc of processes) {
    const id = identifyProcess(proc, osHint);
    identifications.push(id);
    if (id.normalizedName) {
      normSet.add(id.normalizedName);
    }
    if (id.signature || id.cmdKeywords.length > 0) {
      identifiedCount++;
    }
    if (id.heuristics.length > 0) {
      suspiciousCount++;
    }

    if (id.signature) {
      const sig = id.signature;
      recordFinding(sig.cat, `sig|${sig.cat}|${sig.name}|${sig.vendor}`, () => ({
        signature: sig,
        cat: sig.cat,
        name: sig.name,
        nameEn: sig.nameEn ?? sig.name,
        vendor: sig.vendor,
        vendorEn: sig.vendorEn ?? sig.vendor,
        processName: id.rawName || id.normalizedName,
        count: 1,
      }));
    }

    for (const kw of id.cmdKeywords) {
      recordFinding(kw.cat, `cmd|${kw.cat}|${kw.name}`, () => ({
        cmdKeyword: kw,
        cat: kw.cat,
        name: kw.name,
        nameEn: kw.nameEn ?? kw.name,
        vendor: '命令行识别',
        vendorEn: 'Command Line',
        processName: id.rawName || id.normalizedName,
        count: 1,
      }));
    }
  }

  const hostClues: HostClueCode[] = [];
  const hasAnyNorm = (set: Set<string>): boolean => {
    for (const item of set) {
      if (normSet.has(item)) return true;
    }
    return false;
  };
  if (hasAnyNorm(DOMAIN_CLUE_PROCS)) hostClues.push('domain');
  if (hasAnyNorm(RDP_CLUE_PROCS)) hostClues.push('rdp');
  if (hasAnyNorm(WINRM_CLUE_PROCS)) hostClues.push('winrm');
  if (hasAnyNorm(VM_GUEST_PROCS)) hostClues.push('vm_guest');
  if (hasAnyNorm(VM_HOST_PROCS)) hostClues.push('vm_host');

  return {
    identifications,
    analysis: {
      platform,
      totalCount: processes.length,
      identifiedCount,
      suspiciousCount,
      keyFindings,
      hostClues,
    },
  };
}

export function pickLocalizedText(locale: Locale, zh: string, en: string): string {
  const byLocale: Record<Locale, string> = { zh, en };
  return byLocale[locale];
}

export function localizedSignatureName(sig: ProcessSignatureRecord, locale: Locale): string {
  return pickLocalizedText(locale, sig.name, sig.nameEn ?? sig.name);
}

export function localizedSignatureVendor(sig: ProcessSignatureRecord, locale: Locale): string {
  return pickLocalizedText(locale, sig.vendor, sig.vendorEn ?? sig.vendor);
}

export function localizedSignatureDesc(sig: ProcessSignatureRecord, locale: Locale): string {
  return pickLocalizedText(locale, sig.desc, sig.descEn);
}

export function localizedCmdKeywordName(kw: ProcessCmdKeywordRecord, locale: Locale): string {
  return pickLocalizedText(locale, kw.name, kw.nameEn ?? kw.name);
}

export function localizedCmdKeywordDesc(kw: ProcessCmdKeywordRecord, locale: Locale): string {
  return pickLocalizedText(locale, kw.desc, kw.descEn);
}

export function localizedCategoryLabel(cat: SignatureCategory, locale: Locale): string {
  const meta = SIGNATURE_CATEGORIES[cat];
  return pickLocalizedText(locale, meta.label, meta.labelEn);
}

export function isHighAttentionCategory(cat: SignatureCategory): boolean {
  return cat === 'av' || cat === 'tool' || cat === 'tunnel' || cat === 'remote';
}

export function isImportantSignatureCategory(cat: SignatureCategory): boolean {
  return cat !== 'system' && cat !== 'update' && cat !== 'desktop' && cat !== 'other';
}

const SUSPECT_PATH_LABEL_KEYS: Readonly<Record<SuspectPathKind, I18nKey>> = {
  user_temp: 'procnet.path_user_temp',
  sys_temp: 'procnet.path_sys_temp',
  temp: 'procnet.path_temp',
  tmp: 'procnet.path_tmp',
  downloads: 'procnet.path_downloads',
  public: 'procnet.path_public',
  linux_tmp: 'procnet.path_linux_tmp',
  dev_shm: 'procnet.path_dev_shm',
  var_tmp: 'procnet.path_var_tmp',
  run_shm: 'procnet.path_run_shm',
};

const HOST_CLUE_LABEL_KEYS: Readonly<Record<HostClueCode, I18nKey>> = {
  domain: 'procnet.profile_clue_domain',
  rdp: 'procnet.profile_clue_rdp',
  winrm: 'procnet.profile_clue_winrm',
  vm_guest: 'procnet.profile_clue_vm_guest',
  vm_host: 'procnet.profile_clue_vm_host',
};

const MATCH_TYPE_LABEL_KEYS: Readonly<Record<SignatureMatchType, I18nKey>> = {
  exact: 'settings.proc_tags_match_exact',
  prefix: 'settings.proc_tags_match_prefix',
  truncated: 'settings.proc_tags_match_truncated',
};

export function formatProcessHeuristic(flag: ProcessHeuristicFlag, t: TranslateFn): string {
  switch (flag.code) {
    case 'non_ascii':
      return t('procnet.heuristic_non_ascii');
    case 'double_ext':
      return t('procnet.heuristic_double_ext');
    case 'typosquat':
      return t('procnet.heuristic_typosquat', { target: flag.target ?? '' });
    case 'suspect_path': {
      const dirKey = flag.pathKind ? SUSPECT_PATH_LABEL_KEYS[flag.pathKind] : 'procnet.path_temp';
      return t('procnet.heuristic_suspect_path', { dir: t(dirKey) });
    }
    case 'unc_path':
      return t('procnet.heuristic_unc_path');
  }
}

export function formatHostClue(clue: HostClueCode, t: TranslateFn): string {
  return t(HOST_CLUE_LABEL_KEYS[clue]);
}

export function formatSignatureMatchType(matchType: SignatureMatchType, t: TranslateFn): string {
  return t(MATCH_TYPE_LABEL_KEYS[matchType]);
}

export function highestHeuristicSeverity(
  flags: readonly ProcessHeuristicFlag[]
): HeuristicSeverity | null {
  let severity: HeuristicSeverity | null = null;
  for (const flag of flags) {
    if (flag.severity === 'high') return 'high';
    if (flag.severity === 'warn') severity = 'warn';
  }
  return severity;
}

export function signatureCategoryTone(cat: SignatureCategory): ProcessTagTone {
  switch (cat) {
    case 'av':
      return 'danger';
    case 'tool':
    case 'tunnel':
    case 'remote':
      return 'warn';
    case 'web':
      return 'success';
    case 'container':
    case 'midware':
      return 'purple';
    case 'db':
    case 'vpn':
    case 'cloud':
      return 'info';
    default:
      return 'neutral';
  }
}
