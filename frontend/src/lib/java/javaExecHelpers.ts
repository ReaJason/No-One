import type { SysInfoSnapshotData } from '../../components/diagnostics/formatters';
import type {
  JavaExecHistoryEntry,
  JavaExecPanelId,
  JavaExecParentSpec,
  JavaJARParentKind,
  JavaJARParentSpec,
  JavaSnippetCompiledClass,
  Site,
} from '../../types';

export const JAVA_EXEC_PANELS: readonly JavaExecPanelId[] = ['code', 'jar', 'native'];

export type JavaExecInitialActionKind =
  | 'jar_list'
  | 'jna_status'
  | 'mode_bytecode'
  | 'tab_jna'
  | 'open_history';

export interface JavaTargetEnv {
  javaVersion: string;
  recommendedTargetRelease: number;
  osName: string;
  osFamily: '' | 'darwin' | 'windows' | 'linux';
  osArch: string;
  normalizedArch: '' | 'aarch64' | 'x86_64' | 'x86';
  bits: '' | '64' | '32';
  tempDir: string;
  workDir: string;
}

export function parseJavaMajorRelease(rawVersion?: string | null, explicitMajor?: number): number {
  let major = typeof explicitMajor === 'number' && explicitMajor > 0 ? explicitMajor : 0;
  if (major <= 0 && rawVersion) {
    const clean = rawVersion.trim();
    const match = clean.match(/^(\d+)(?:\.(\d+))?/);
    if (match) {
      const first = Number.parseInt(match[1], 10);
      const second = match[2] ? Number.parseInt(match[2], 10) : 0;
      major = first === 1 && second > 0 ? second : first;
    }
  }
  if (!Number.isFinite(major) || major <= 0) return 8;
  return Math.max(8, Math.min(25, major));
}

export function deriveJavaTargetEnvFromDiagnostics(
  site: Pick<Site, 'capabilities' | 'runtime_info'> | null | undefined,
  snap: SysInfoSnapshotData | null | undefined
): JavaTargetEnv {
  const capRt = site?.capabilities?.runtime;
  const javaVersion =
    snap?.runtime?.language_version?.trim() ||
    capRt?.version?.trim() ||
    site?.runtime_info?.version?.trim() ||
    '';
  const recommendedTargetRelease = parseJavaMajorRelease(javaVersion, snap?.runtime?.major);

  const osName = snap?.host?.os_name?.trim() || capRt?.os?.trim() || '';
  const osLower = (snap?.host?.os_family || osName).toLowerCase();
  let osFamily: JavaTargetEnv['osFamily'] = '';
  if (osLower.includes('mac') || osLower.includes('darwin') || osLower.includes('os x')) {
    osFamily = 'darwin';
  } else if (osLower.includes('win')) {
    osFamily = 'windows';
  } else if (osLower.includes('linux')) {
    osFamily = 'linux';
  }

  const osArch = snap?.host?.arch?.trim() || capRt?.arch?.trim() || '';
  const archLower = osArch.toLowerCase();
  let normalizedArch: JavaTargetEnv['normalizedArch'] = '';
  if (archLower.includes('arm64') || archLower.includes('aarch64')) {
    normalizedArch = 'aarch64';
  } else if (archLower.includes('64') || archLower.includes('amd64')) {
    normalizedArch = 'x86_64';
  } else if (archLower.includes('86')) {
    normalizedArch = 'x86';
  }

  let bits: JavaTargetEnv['bits'] = '';
  if (snap?.runtime?.bitness === 64) {
    bits = '64';
  } else if (snap?.runtime?.bitness === 32) {
    bits = '32';
  } else if (normalizedArch === 'aarch64' || normalizedArch === 'x86_64') {
    bits = '64';
  } else if (normalizedArch === 'x86') {
    bits = '32';
  }

  return {
    javaVersion,
    recommendedTargetRelease,
    osName,
    osFamily,
    osArch,
    normalizedArch,
    bits,
    tempDir: snap?.filesystem?.temp_dir?.trim() || '',
    workDir: snap?.filesystem?.working_dir?.trim() || capRt?.work_dir?.trim() || '',
  };
}

export function isJavaExecPanelId(raw: string | null | undefined): raw is JavaExecPanelId {
  if (!raw) return false;
  return (JAVA_EXEC_PANELS as readonly string[]).includes(raw);
}

export function normalizeJavaExecPanel(raw?: string | null): {
  panel: JavaExecPanelId;
  subAction?: JavaExecInitialActionKind;
} {
  switch ((raw ?? '').trim()) {
    case 'code':
    case 'snippet':
      return { panel: 'code' };
    case 'bytecode':
      return { panel: 'code', subAction: 'mode_bytecode' };
    case 'jar':
      return { panel: 'jar' };
    case 'native':
      return { panel: 'native' };
    case 'jna':
      return { panel: 'native', subAction: 'tab_jna' };
    case 'history':
      return { panel: 'code', subAction: 'open_history' };
    default:
      return { panel: 'code' };
  }
}

export function parseJavaExecQueryParams(search: string): {
  panel: JavaExecPanelId;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const { panel, subAction } = normalizeJavaExecPanel(params.get('panel'));
  const rawAction = params.get('action')?.trim();
  const action = rawAction || subAction;
  return action ? { panel, action } : { panel };
}

export interface ResolvedJavaExecInitialAction {
  targetPanel: JavaExecPanelId;
  kind: JavaExecInitialActionKind | null;
}

export function resolveJavaExecInitialAction(
  currentPanel: JavaExecPanelId,
  rawAction?: string | null
): ResolvedJavaExecInitialAction {
  const action = rawAction?.trim();
  switch (action) {
    case 'probe':
      return { targetPanel: currentPanel, kind: null };
    case 'jar_list':
      return { targetPanel: 'jar', kind: 'jar_list' };
    case 'jna_status':
      return { targetPanel: 'native', kind: 'jna_status' };
    case 'native_probe':
      return { targetPanel: 'native', kind: null };
    case 'mode_bytecode':
      return { targetPanel: 'code', kind: 'mode_bytecode' };
    case 'tab_jna':
      return { targetPanel: 'native', kind: 'tab_jna' };
    case 'open_history':
      return { targetPanel: currentPanel, kind: 'open_history' };
    default:
      return { targetPanel: currentPanel, kind: null };
  }
}

export interface ClassHeaderInfo {
  valid: boolean;
  magic: string;
  minorVersion: number;
  majorVersion: number;
  javaRelease: string;
  sizeBytes: number;
}

const MAJOR_TO_JAVA: Record<number, string> = {
  49: 'Java 5',
  50: 'Java 6',
  51: 'Java 7',
  52: 'Java 8',
  53: 'Java 9',
  54: 'Java 10',
  55: 'Java 11',
  56: 'Java 12',
  57: 'Java 13',
  58: 'Java 14',
  59: 'Java 15',
  60: 'Java 16',
  61: 'Java 17',
  62: 'Java 18',
  63: 'Java 19',
  64: 'Java 20',
  65: 'Java 21',
  66: 'Java 22',
  67: 'Java 23',
  68: 'Java 24',
  69: 'Java 25',
};

export function formatJavaMajorVersion(major?: number): string {
  if (!major || major <= 0) return '-';
  return MAJOR_TO_JAVA[major] ?? `major ${major}`;
}

export function inspectClassBytesHeader(bytes: Uint8Array): ClassHeaderInfo {
  if (bytes.length < 8) {
    return {
      valid: false,
      magic: '',
      minorVersion: 0,
      majorVersion: 0,
      javaRelease: '',
      sizeBytes: bytes.length,
    };
  }
  const magic = Array.from(bytes.slice(0, 4))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('');
  const minorVersion = (bytes[4] << 8) | bytes[5];
  const majorVersion = (bytes[6] << 8) | bytes[7];
  const valid = magic === 'cafebabe';
  return {
    valid,
    magic,
    minorVersion,
    majorVersion,
    javaRelease: valid ? formatJavaMajorVersion(majorVersion) : '',
    sizeBytes: bytes.length,
  };
}

export function detectDroppedCodeFileKind(
  filename: string,
  bytes: Uint8Array
): 'bytecode' | 'source' {
  if (filename.trim().toLowerCase().endsWith('.class')) {
    return 'bytecode';
  }
  if (
    bytes.length >= 4 &&
    bytes[0] === 0xca &&
    bytes[1] === 0xfe &&
    bytes[2] === 0xba &&
    bytes[3] === 0xbe
  ) {
    return 'bytecode';
  }
  return 'source';
}

export function bytesToBase64(bytes: Uint8Array): string {
  let bin = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export function decodeBase64Header(b64: string): ClassHeaderInfo | null {
  const clean = b64.replace(/\s+/g, '');
  if (clean.length < 12) return null;
  try {
    const prefixLen = Math.min(clean.length, 16);
    const slice = clean.slice(0, prefixLen - (prefixLen % 4));
    const bin = atob(slice);
    const arr = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      arr[i] = bin.charCodeAt(i);
    }
    return inspectClassBytesHeader(arr);
  } catch {
    return null;
  }
}

export function decodeHexHeader(hex: string): ClassHeaderInfo | null {
  let clean = hex.replace(/\s+/g, '').toLowerCase();
  if (clean.startsWith('0x')) clean = clean.slice(2);
  if (clean.length < 16) return null;
  if (!/^[0-9a-f]+$/.test(clean.slice(0, 16))) return null;
  const arr = new Uint8Array(8);
  for (let i = 0; i < 8; i++) {
    arr[i] = Number.parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  }
  return inspectClassBytesHeader(arr);
}

export type JavaExecUiParentMode = 'tccl' | 'system' | 'jdk_only' | 'jars' | 'loader';

export interface JavaExecUiParentState {
  mode: JavaExecUiParentMode;
  jarIds: string[];
  loaderId: string;
}

export function parseJarIdList(raw: string, existing?: readonly string[]): string[] {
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

export function buildJavaExecParentSpec(input: {
  mode: JavaExecUiParentMode;
  jarIds?: readonly string[];
  manualJarIds?: string;
  loaderId?: string;
}): { spec: JavaExecParentSpec | null; error?: 'missing_jar_ids' | 'missing_loader_id' } {
  switch (input.mode) {
    case 'tccl':
      return { spec: { kind: 'tccl' } };
    case 'system':
      return { spec: { kind: 'system' } };
    case 'jdk_only':
      return { spec: { kind: 'jdk_only' } };
    case 'jars': {
      const merged = parseJarIdList(input.manualJarIds ?? '', input.jarIds);
      if (merged.length === 0) {
        return { spec: null, error: 'missing_jar_ids' };
      }
      return { spec: { kind: 'jars', jar_ids: merged } };
    }
    case 'loader': {
      const loaderId = (input.loaderId ?? '').trim();
      if (!loaderId) {
        return { spec: null, error: 'missing_loader_id' };
      }
      return { spec: { kind: 'loader', loader_id: loaderId } };
    }
  }
}

export function buildJavaJARParentSpec(input: {
  mode: JavaJARParentKind;
  jarIds?: readonly string[];
  manualJarIds?: string;
  loaderId?: string;
}): { spec: JavaJARParentSpec | null; error?: 'missing_jar_ids' | 'missing_loader_id' } {
  switch (input.mode) {
    case 'jdk_only':
    case 'target_tccl':
    case 'target_system':
      return { spec: { kind: input.mode } };
    case 'jar':
    case 'jars': {
      const merged = parseJarIdList(input.manualJarIds ?? '', input.jarIds);
      if (merged.length === 0) {
        return { spec: null, error: 'missing_jar_ids' };
      }
      if (merged.length === 1 && input.mode === 'jar') {
        return { spec: { kind: 'jar', jar_id: merged[0] } };
      }
      return { spec: { kind: 'jars', jar_ids: merged } };
    }
    case 'loader': {
      const loaderId = (input.loaderId ?? '').trim();
      if (!loaderId) {
        return { spec: null, error: 'missing_loader_id' };
      }
      return { spec: { kind: 'loader', loader_id: loaderId } };
    }
  }
}

export function extractUiParentStateFromSpec(
  rawParent?: Partial<JavaExecParentSpec> | string | null
): JavaExecUiParentState {
  if (!rawParent) {
    return { mode: 'tccl', jarIds: [], loaderId: '' };
  }
  if (typeof rawParent === 'string') {
    const kind = rawParent.trim().toLowerCase();
    if (kind === 'jdk_only') return { mode: 'jdk_only', jarIds: [], loaderId: '' };
    if (kind === 'system' || kind === 'target_system') {
      return { mode: 'system', jarIds: [], loaderId: '' };
    }
    if (kind === 'jar' || kind === 'jars') return { mode: 'jars', jarIds: [], loaderId: '' };
    if (kind === 'loader') return { mode: 'loader', jarIds: [], loaderId: '' };
    return { mode: 'tccl', jarIds: [], loaderId: '' };
  }
  const kind = (rawParent.kind ?? '').trim().toLowerCase();
  switch (kind) {
    case 'jdk_only':
      return { mode: 'jdk_only', jarIds: [], loaderId: '' };
    case 'system':
    case 'target_system':
      return { mode: 'system', jarIds: [], loaderId: '' };
    case 'jar':
    case 'jars':
      return {
        mode: 'jars',
        jarIds: parseJarIdList(rawParent.jar_id ?? '', rawParent.jar_ids),
        loaderId: '',
      };
    case 'loader':
      return {
        mode: 'loader',
        jarIds: [],
        loaderId: (rawParent.loader_id ?? '').trim(),
      };
    default:
      return { mode: 'tccl', jarIds: [], loaderId: '' };
  }
}

export function parseJavaExecParams(raw: string): {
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

export function buildJarCallTemplate(className: string, methodName?: string): string {
  const fqcn = className.trim();
  if (!fqcn) {
    return 'return "ready";';
  }
  const lastDot = fqcn.lastIndexOf('.');
  const hasPackage = lastDot > 0;
  const simpleName = hasPackage ? fqcn.slice(lastDot + 1) : fqcn;
  const method = (methodName ?? '').trim();
  const lines: string[] = [];
  if (hasPackage) {
    lines.push(`import ${fqcn};`);
    lines.push('');
  }
  if (method) {
    if (hasPackage) {
      lines.push(`Object instance = new ${simpleName}();`);
      lines.push(`return String.valueOf(instance.${method}());`);
    } else {
      lines.push(`Class<?> cls = Class.forName("${fqcn}");`);
      lines.push(`Object instance = cls.getDeclaredConstructor().newInstance();`);
      lines.push(`return String.valueOf(cls.getMethod("${method}").invoke(instance));`);
    }
  } else if (hasPackage) {
    lines.push(`Class<?> cls = ${simpleName}.class;`);
    lines.push(`Object instance = cls.getDeclaredConstructor().newInstance();`);
    lines.push('return String.valueOf(instance);');
  } else {
    lines.push(`Class<?> cls = Class.forName("${fqcn}");`);
    lines.push('Object instance = cls.getDeclaredConstructor().newInstance();');
    lines.push('return String.valueOf(instance);');
  }
  return lines.join('\n');
}

export const JAVA_EXEC_MCP_TOOL_SOURCES: readonly string[] = [
  'inspect_java_code_exec',
  'run_java_bytecode',
  'run_java_snippet',
  'manage_java_jna_tool',
  'invoke_java_native',
  'load_java_jar',
  'invoke_java_jar',
  'unload_java_jar',
  'execute_native_shellcode',
  'execute_native_pe',
];

const JAVA_EXEC_MCP_TOOL_SOURCE_SET = new Set(JAVA_EXEC_MCP_TOOL_SOURCES);

export interface JavaExecSourceMeta {
  label: string;
  variant: 'default' | 'secondary' | 'outline';
}

export function classifyJavaExecSource(source?: string): JavaExecSourceMeta {
  const s = (source ?? '').trim();
  if (s === 'plugins') {
    return { label: 'Plugins', variant: 'outline' };
  }
  if (s === 'run_target_toolkit') {
    return { label: 'MCP toolkit', variant: 'secondary' };
  }
  if (JAVA_EXEC_MCP_TOOL_SOURCE_SET.has(s)) {
    return { label: `MCP: ${s}`, variant: 'secondary' };
  }
  return { label: 'Java Exec', variant: 'default' };
}

export interface SnippetHandoffArtifact {
  artifactId: string;
  primaryClass: string;
  targetRelease: number;
  classes: JavaSnippetCompiledClass[];
  singleClassBytesB64?: string;
}

export function canSendSnippetToBytecode(
  artifact: SnippetHandoffArtifact | null | undefined
): boolean {
  if (!artifact) return false;
  return artifact.classes.length === 1 && Boolean(artifact.singleClassBytesB64);
}

export function shouldStageSnippetInJar(
  artifact: SnippetHandoffArtifact | null | undefined
): boolean {
  if (!artifact) return false;
  return artifact.classes.length > 1;
}

export type JavaExecHistoryRefill =
  | {
      kind: 'code_source';
      targetPanel: 'code';
      source: string;
      method: string;
      argsText: string;
      paramsText: string;
      targetRelease: string;
      timeoutMs: string;
      parent: JavaExecUiParentState;
    }
  | {
      kind: 'code_bytecode';
      targetPanel: 'code';
      className: string;
      method: string;
      argsText: string;
      timeoutMs: string;
      parent: JavaExecUiParentState;
      artifactId?: string;
      classBytesB64?: string;
      classBytesHex?: string;
    }
  | {
      kind: 'jar_invoke';
      targetPanel: 'jar';
      jarId: string;
      className: string;
      method: string;
    }
  | {
      kind: 'native_shellcode';
      targetPanel: 'native';
      declaredOs: string;
      declaredArch: string;
      declaredBits: string;
      executionMode: 'helper' | 'in_process';
      payloadPath: string;
      argText: string;
    }
  | {
      kind: 'native_pe';
      targetPanel: 'native';
      payloadPath: string;
      exportName: string;
      argText: string;
    };

function asString(value: unknown): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return '';
}

function asStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.map((v) => asString(v)).filter((v) => v.length > 0);
}

function formatParamsForEditor(raw: unknown): string {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return '';
  const entries = Object.entries(raw as Record<string, unknown>);
  if (entries.length === 0) return '';
  return entries.map(([k, v]) => `${k}=${asString(v)}`).join('\n');
}

export function mapHistoryEntryToRefill(
  entry: Pick<JavaExecHistoryEntry, 'panel' | 'action' | 'request'> | null | undefined
): JavaExecHistoryRefill | null {
  if (!entry || !entry.request || typeof entry.request !== 'object') return null;
  const req = entry.request;
  const panel = (entry.panel ?? '').trim().toLowerCase();
  const action = (entry.action ?? '').trim().toLowerCase();

  if (panel === 'snippet' || panel === 'code') {
    const rawSource = asString(req.source);
    const rawBody = asString(req.body);
    const imports = asStringArray(req.imports);
    let source = rawSource;
    if (!source && rawBody) {
      const importLines = imports.map((imp) => {
        const clean = imp.trim().replace(/;$/, '');
        return clean.startsWith('import ') ? `${clean};` : `import ${clean};`;
      });
      source = importLines.length > 0 ? `${importLines.join('\n')}\n\n${rawBody}` : rawBody;
    }
    if (!source.trim()) return null;
    const rawRel = Number(req.target_release);
    const targetRelease = Number.isFinite(rawRel) && rawRel > 0 ? String(rawRel) : 'auto';
    const rawTimeout = Number(req.timeout_ms);
    const timeoutMs = Number.isFinite(rawTimeout) && rawTimeout > 0 ? String(rawTimeout) : '10000';
    return {
      kind: 'code_source',
      targetPanel: 'code',
      source,
      method: asString(req.method),
      argsText: asStringArray(req.args).join('\n'),
      paramsText: formatParamsForEditor(req.params),
      targetRelease,
      timeoutMs,
      parent: extractUiParentStateFromSpec(
        req.parent as Partial<JavaExecParentSpec> | string | null | undefined
      ),
    };
  }

  if (panel === 'bytecode') {
    const className = asString(req.class_name);
    const method = asString(req.method);
    const argsText = asString(req.args);
    const artifactId = asString(req.source_artifact_id || req.artifact_id) || undefined;
    const classBytesB64 = asString(req.class_bytes_b64) || undefined;
    const classBytesHex = asString(req.class_bytes_hex) || undefined;
    if (!className && !method && !artifactId && !classBytesB64 && !classBytesHex) {
      return null;
    }
    const rawTimeout = Number(req.timeout_ms);
    const timeoutMs = Number.isFinite(rawTimeout) && rawTimeout > 0 ? String(rawTimeout) : '30000';
    return {
      kind: 'code_bytecode',
      targetPanel: 'code',
      className,
      method,
      argsText,
      timeoutMs,
      parent: extractUiParentStateFromSpec(
        req.parent as Partial<JavaExecParentSpec> | string | null | undefined
      ),
      artifactId,
      classBytesB64,
      classBytesHex,
    };
  }

  if (panel === 'jar' && (action === 'invoke' || action === 'run_main')) {
    const jarId = asString(req.jar_id);
    if (!jarId) return null;
    return {
      kind: 'jar_invoke',
      targetPanel: 'jar',
      jarId,
      className: asString(req.class_name),
      method: asString(req.method) || (action === 'run_main' ? 'main' : 'run'),
    };
  }

  if (panel === 'native' && action === 'shellcode') {
    const modeRaw = asString(req.execution_mode).toLowerCase();
    return {
      kind: 'native_shellcode',
      targetPanel: 'native',
      declaredOs: asString(req.declared_os),
      declaredArch: asString(req.declared_arch),
      declaredBits: asString(req.declared_bits),
      executionMode: modeRaw === 'in_process' ? 'in_process' : 'helper',
      payloadPath: asString(req.payload_path),
      argText: asString(req.arg_text),
    };
  }

  if (panel === 'native' && action === 'pe') {
    return {
      kind: 'native_pe',
      targetPanel: 'native',
      payloadPath: asString(req.payload_path),
      exportName: asString(req.export_name),
      argText: asString(req.arg_text),
    };
  }

  return null;
}
