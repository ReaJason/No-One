import type { JavaExecPanelId, JavaSnippetCompiledClass } from '../types';

export const JAVA_EXEC_PANELS: readonly JavaExecPanelId[] = [
  'bytecode',
  'snippet',
  'jna',
  'jar',
  'native',
  'history',
];

export function isJavaExecPanelId(raw: string | null | undefined): raw is JavaExecPanelId {
  if (!raw) return false;
  return (JAVA_EXEC_PANELS as readonly string[]).includes(raw);
}

export function parseJavaExecQueryParams(search: string): {
  panel: JavaExecPanelId;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const rawPanel = params.get('panel');
  const panel: JavaExecPanelId = isJavaExecPanelId(rawPanel) ? rawPanel : 'bytecode';
  const rawAction = params.get('action')?.trim();
  return rawAction ? { panel, action: rawAction } : { panel };
}

export type JavaExecInitialActionKind = 'probe' | 'jar_list' | 'jna_status' | 'native_probe';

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
      return { targetPanel: currentPanel, kind: 'probe' };
    case 'jar_list':
      return { targetPanel: 'jar', kind: 'jar_list' };
    case 'jna_status':
      return { targetPanel: 'jna', kind: 'jna_status' };
    case 'native_probe':
      return { targetPanel: 'native', kind: 'native_probe' };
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
