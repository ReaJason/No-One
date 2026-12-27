import type { SysInfoSnapshotData } from '../../components/diagnostics/formatters';
import type { TranslateFn } from '../i18n/en.ts';
import { parsePEHeader, type PEArch, type PEFormat } from '../peParser.ts';
import type {
  DotNetExecHistoryEntry,
  DotNetExecPanelId,
  DotNetExecParentKind,
  DotNetExecParentSpec,
  DotNetExecStatusData,
  Site,
} from '../../types';

export const DOTNET_EXEC_PANELS: readonly DotNetExecPanelId[] = [
  'assembly',
  'snippet',
  'interop',
  'bundle',
  'native',
];

export type DotNetExecInitialActionKind =
  | 'assembly_list'
  | 'compiler_status'
  | 'interop_status'
  | 'bundle_list'
  | 'native_probe'
  | 'open_history';

export interface DotNetTargetEnv {
  runtimeTier: string;
  runtimeVersion: string;
  hostTrack: string;
  osName: string;
  osFamily: '' | 'darwin' | 'windows' | 'linux';
  osArch: string;
  normalizedArch: '' | 'aarch64' | 'x86_64' | 'x86';
  bits: '' | '64' | '32';
  libcFamily: string;
  stagingDir: string;
  workDir: string;
}

export function deriveDotNetTargetEnvFromStatusAndDiag(
  site: Pick<Site, 'capabilities' | 'runtime_info'> | null | undefined,
  status: DotNetExecStatusData | null | undefined,
  snap: SysInfoSnapshotData | null | undefined
): DotNetTargetEnv {
  const capRt = site?.capabilities?.runtime;
  const runtimeVersion =
    status?.runtime_version?.trim() ||
    snap?.runtime?.language_version?.trim() ||
    capRt?.version?.trim() ||
    site?.runtime_info?.version?.trim() ||
    '';
  const runtimeTier = status?.runtime_tier?.trim() || '';
  const hostTrack =
    status?.host_track?.trim() || site?.capabilities?.capabilities?.host_track?.trim() || '';

  const osName = status?.os_name?.trim() || snap?.host?.os_name?.trim() || capRt?.os?.trim() || '';
  const osLower = (status?.os_family || snap?.host?.os_family || osName).toLowerCase();
  let osFamily: DotNetTargetEnv['osFamily'] = '';
  if (osLower.includes('mac') || osLower.includes('darwin') || osLower.includes('os x')) {
    osFamily = 'darwin';
  } else if (osLower.includes('win')) {
    osFamily = 'windows';
  } else if (osLower.includes('linux')) {
    osFamily = 'linux';
  }

  const osArch = status?.os_arch?.trim() || snap?.host?.arch?.trim() || capRt?.arch?.trim() || '';
  const archLower = osArch.toLowerCase();
  let normalizedArch: DotNetTargetEnv['normalizedArch'] = '';
  if (archLower.includes('arm64') || archLower.includes('aarch64')) {
    normalizedArch = 'aarch64';
  } else if (archLower.includes('64') || archLower.includes('amd64')) {
    normalizedArch = 'x86_64';
  } else if (archLower.includes('86')) {
    normalizedArch = 'x86';
  }

  let bits: DotNetTargetEnv['bits'] = '';
  if (status?.bits === '64' || status?.bits === '32') {
    bits = status.bits;
  } else if (snap?.runtime?.bitness === 64) {
    bits = '64';
  } else if (snap?.runtime?.bitness === 32) {
    bits = '32';
  } else if (normalizedArch === 'aarch64' || normalizedArch === 'x86_64') {
    bits = '64';
  } else if (normalizedArch === 'x86') {
    bits = '32';
  }

  return {
    runtimeTier,
    runtimeVersion,
    hostTrack,
    osName,
    osFamily,
    osArch,
    normalizedArch,
    bits,
    libcFamily: status?.libc_family?.trim() || '',
    stagingDir: status?.staging_dir?.trim() || snap?.filesystem?.temp_dir?.trim() || '',
    workDir: snap?.filesystem?.working_dir?.trim() || capRt?.work_dir?.trim() || '',
  };
}

export function isDotNetExecPanelId(raw: string | null | undefined): raw is DotNetExecPanelId {
  if (!raw) return false;
  return (DOTNET_EXEC_PANELS as readonly string[]).includes(raw);
}

export function normalizeDotNetExecPanel(raw?: string | null): {
  panel: DotNetExecPanelId;
  subAction?: DotNetExecInitialActionKind;
} {
  switch ((raw ?? '').trim().toLowerCase()) {
    case 'assembly':
      return { panel: 'assembly' };
    case 'snippet':
    case 'code':
      return { panel: 'snippet' };
    case 'interop':
      return { panel: 'interop' };
    case 'bundle':
      return { panel: 'bundle' };
    case 'native':
      return { panel: 'native' };
    case 'history':
      return { panel: 'assembly', subAction: 'open_history' };
    default:
      return { panel: 'assembly' };
  }
}

export function parseDotNetExecQueryParams(search: string): {
  panel: DotNetExecPanelId;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const { panel, subAction } = normalizeDotNetExecPanel(params.get('panel'));
  const rawAction = params.get('action')?.trim();
  const action = rawAction || subAction;
  return action ? { panel, action } : { panel };
}

export interface ResolvedDotNetExecInitialAction {
  targetPanel: DotNetExecPanelId;
  kind: DotNetExecInitialActionKind | null;
}

export function resolveDotNetExecInitialAction(
  currentPanel: DotNetExecPanelId,
  rawAction?: string | null
): ResolvedDotNetExecInitialAction {
  const action = rawAction?.trim().toLowerCase();
  switch (action) {
    case 'assembly_list':
      return { targetPanel: 'assembly', kind: 'assembly_list' };
    case 'compiler_status':
      return { targetPanel: 'snippet', kind: 'compiler_status' };
    case 'interop_status':
      return { targetPanel: 'interop', kind: 'interop_status' };
    case 'bundle_list':
      return { targetPanel: 'bundle', kind: 'bundle_list' };
    case 'native_probe':
      return { targetPanel: 'native', kind: 'native_probe' };
    case 'open_history':
      return { targetPanel: currentPanel, kind: 'open_history' };
    default:
      return { targetPanel: currentPanel, kind: null };
  }
}

export interface DotNetPEHeaderInfo {
  valid: boolean;
  isPE: boolean;
  format?: PEFormat;
  arch: PEArch;
  bits: 32 | 64 | 0;
  imageType?: 'DLL' | 'EXE';
  hasClrHeader: boolean;
  isILOnly: boolean;
  isMixedMode: boolean;
  isNativeOnly: boolean;
  clrRuntimeMajor?: number;
  clrRuntimeMinor?: number;
  clrFlags?: number;
  sizeBytes: number;
  errorReason?: 'not_pe' | 'truncated' | 'native_image' | 'mixed_mode';
}

const IMAGE_COR20_FLAGS_ILONLY = 0x00000001;
const PE32_MAGIC = 0x010b;
const PE32_PLUS_MAGIC = 0x020b;

function rvaToOffset(rva: number, bytes: Uint8Array, view: DataView, peOffset: number): number {
  const coffOffset = peOffset + 4;
  const sectionCount = view.getUint16(coffOffset + 2, true);
  const sizeOfOptionalHeader = view.getUint16(coffOffset + 16, true);
  const secTableOffset = peOffset + 24 + sizeOfOptionalHeader;
  for (let i = 0; i < sectionCount; i++) {
    const off = secTableOffset + i * 40;
    if (off + 40 > bytes.length) break;
    const virtualSize = view.getUint32(off + 8, true);
    const virtualAddress = view.getUint32(off + 12, true);
    const sizeOfRawData = view.getUint32(off + 16, true);
    const pointerToRawData = view.getUint32(off + 20, true);
    const span = Math.max(virtualSize, sizeOfRawData);
    if (span === 0) continue;
    if (rva >= virtualAddress && rva < virtualAddress + span) {
      const delta = rva - virtualAddress;
      if (delta >= sizeOfRawData) return -1;
      const fileOff = pointerToRawData + delta;
      return fileOff >= 0 && fileOff < bytes.length ? fileOff : -1;
    }
  }
  if (sectionCount === 0 && rva < bytes.length) return rva;
  return -1;
}

export function inspectDotNetPEHeader(bytes: Uint8Array): DotNetPEHeaderInfo {
  const pe = parsePEHeader(bytes);
  if (!pe) {
    return {
      valid: false,
      isPE: false,
      arch: 'unknown',
      bits: 0,
      hasClrHeader: false,
      isILOnly: false,
      isMixedMode: false,
      isNativeOnly: false,
      sizeBytes: bytes.length,
      errorReason: bytes.length < 64 ? 'truncated' : 'not_pe',
    };
  }

  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const peOffset = view.getUint32(0x3c, true);
  const coffOffset = peOffset + 4;
  const sizeOfOptionalHeader = view.getUint16(coffOffset + 16, true);
  const optOffset = peOffset + 24;
  const optMagic = view.getUint16(optOffset, true);
  const rvaCountRelOffset = optMagic === PE32_PLUS_MAGIC ? 108 : optMagic === PE32_MAGIC ? 92 : 92;
  const dataDirRelOffset = optMagic === PE32_PLUS_MAGIC ? 112 : 96;
  const cliDirRelOffset = dataDirRelOffset + 14 * 8;

  if (sizeOfOptionalHeader < cliDirRelOffset + 8) {
    return {
      valid: false,
      isPE: true,
      format: pe.format,
      arch: pe.arch,
      bits: pe.bits,
      imageType: pe.imageType,
      hasClrHeader: false,
      isILOnly: false,
      isMixedMode: false,
      isNativeOnly: true,
      sizeBytes: bytes.length,
      errorReason: 'native_image',
    };
  }

  const rvaCount = view.getUint32(optOffset + rvaCountRelOffset, true);
  const cliRva = rvaCount >= 15 ? view.getUint32(optOffset + cliDirRelOffset, true) : 0;
  const cliSize = rvaCount >= 15 ? view.getUint32(optOffset + cliDirRelOffset + 4, true) : 0;

  if (cliRva === 0 || cliSize < 72) {
    return {
      valid: false,
      isPE: true,
      format: pe.format,
      arch: pe.arch,
      bits: pe.bits,
      imageType: pe.imageType,
      hasClrHeader: false,
      isILOnly: false,
      isMixedMode: false,
      isNativeOnly: true,
      sizeBytes: bytes.length,
      errorReason: 'native_image',
    };
  }

  const cliOff = rvaToOffset(cliRva, bytes, view, peOffset);
  if (cliOff < 0 || cliOff + 20 > bytes.length) {
    return {
      valid: false,
      isPE: true,
      format: pe.format,
      arch: pe.arch,
      bits: pe.bits,
      imageType: pe.imageType,
      hasClrHeader: true,
      isILOnly: false,
      isMixedMode: false,
      isNativeOnly: false,
      sizeBytes: bytes.length,
      errorReason: 'truncated',
    };
  }

  const clrRuntimeMajor = view.getUint16(cliOff + 4, true);
  const clrRuntimeMinor = view.getUint16(cliOff + 6, true);
  const clrFlags = view.getUint32(cliOff + 16, true);
  const isILOnly = (clrFlags & IMAGE_COR20_FLAGS_ILONLY) !== 0;

  return {
    valid: isILOnly,
    isPE: true,
    format: pe.format,
    arch: pe.arch,
    bits: pe.bits,
    imageType: pe.imageType,
    hasClrHeader: true,
    isILOnly,
    isMixedMode: !isILOnly,
    isNativeOnly: false,
    clrRuntimeMajor,
    clrRuntimeMinor,
    clrFlags,
    sizeBytes: bytes.length,
    errorReason: isILOnly ? undefined : 'mixed_mode',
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

export function decodeBase64Bytes(b64: string): Uint8Array | null {
  const clean = b64.replace(/\s+/g, '');
  if (!clean) return null;
  try {
    const bin = atob(clean);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  } catch {
    return null;
  }
}

export function decodeHexBytes(hex: string): Uint8Array | null {
  let clean = hex.replace(/\s+/g, '').toLowerCase();
  if (clean.startsWith('0x')) clean = clean.slice(2);
  if (!clean || clean.length % 2 !== 0 || !/^[0-9a-f]+$/.test(clean)) return null;
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) {
    out[i] = Number.parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

export function detectDroppedDotNetFileKind(
  filename: string,
  bytes: Uint8Array
): 'assembly' | 'bundle' | 'source' {
  const lower = filename.trim().toLowerCase();
  if (lower.endsWith('.zip') || lower.endsWith('.nupkg')) {
    return 'bundle';
  }
  if (lower.endsWith('.dll') || lower.endsWith('.exe')) {
    return 'assembly';
  }
  if (bytes.length >= 2 && bytes[0] === 0x4d && bytes[1] === 0x5a) {
    return 'assembly';
  }
  if (
    bytes.length >= 4 &&
    bytes[0] === 0x50 &&
    bytes[1] === 0x4b &&
    bytes[2] === 0x03 &&
    bytes[3] === 0x04
  ) {
    return 'bundle';
  }
  return 'source';
}

export function parseDotNetIdList(raw: string, existing?: readonly string[]): string[] {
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

export function buildDotNetExecParentSpec(input: {
  kind: DotNetExecParentKind;
  bundleIds?: readonly string[];
  manualBundleIds?: string;
}): { spec: DotNetExecParentSpec | null; error?: 'missing_bundle_ids' } {
  switch (input.kind) {
    case 'target_default':
      return { spec: { kind: 'target_default' } };
    case 'bcl_only':
      return { spec: { kind: 'bcl_only' } };
    case 'bundle': {
      const merged = parseDotNetIdList(input.manualBundleIds ?? '', input.bundleIds);
      if (merged.length === 0) {
        return { spec: null, error: 'missing_bundle_ids' };
      }
      if (merged.length === 1) {
        return { spec: { kind: 'bundle', bundle_id: merged[0], bundle_ids: merged } };
      }
      return { spec: { kind: 'bundle', bundle_ids: merged } };
    }
  }
}

export function parseDotNetExecParams(raw: string): {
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

export const DOTNET_EXEC_MCP_TOOL_SOURCES: readonly string[] = [
  'inspect_dotnet_code_exec',
  'inspect_dotnet_assembly',
  'run_dotnet_assembly',
  'run_dotnet_snippet',
  'manage_dotnet_compiler',
  'manage_dotnet_interop_tool',
  'invoke_dotnet_native',
  'load_dotnet_bundle',
  'inspect_dotnet_bundle',
  'invoke_dotnet_bundle',
  'unload_dotnet_bundle',
  'inspect_dotnet_native',
  'execute_dotnet_native_shellcode',
  'execute_dotnet_native_pe',
];

const DOTNET_EXEC_MCP_TOOL_SOURCE_SET = new Set(DOTNET_EXEC_MCP_TOOL_SOURCES);

export interface DotNetExecSourceMeta {
  label: string;
  variant: 'default' | 'secondary' | 'outline';
}

export function parseNonEmptyLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

export function classifyDotNetExecSource(
  source: string | undefined,
  t: TranslateFn
): DotNetExecSourceMeta {
  const s = (source ?? '').trim();
  if (s === 'plugins') {
    return { label: t('de.source_plugins'), variant: 'outline' };
  }
  if (DOTNET_EXEC_MCP_TOOL_SOURCE_SET.has(s)) {
    return { label: t('de.source_mcp', { tool: s }), variant: 'secondary' };
  }
  if (s === 'dotnet_native') {
    return { label: t('de.source_dotnet_native'), variant: 'outline' };
  }
  return { label: t('de.source_dotnet_exec'), variant: 'default' };
}

export type DotNetExecHistoryRefill =
  | {
      kind: 'assembly_invoke';
      targetPanel: 'assembly';
      asmId: string;
      typeName: string;
      method: string;
      argsText: string;
      timeoutMs: string;
      payloadB64?: string;
      payloadHex?: string;
      artifactId?: string;
      parentKind: DotNetExecParentKind;
      bundleIds: string[];
    }
  | {
      kind: 'snippet_run';
      targetPanel: 'snippet';
      mode: 'body' | 'class';
      source: string;
      importsText: string;
      referencesText: string;
      includeAppReferences: boolean;
      method: string;
      argsText: string;
      paramsText: string;
      timeoutMs: string;
    }
  | {
      kind: 'bundle_invoke';
      targetPanel: 'bundle';
      bundleId: string;
      assemblyName: string;
      typeName: string;
      method: string;
      argsText: string;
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

export function asString(value: unknown, fallback = ''): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return fallback;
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

export function mapDotNetHistoryEntryToRefill(
  entry: Pick<DotNetExecHistoryEntry, 'panel' | 'action' | 'request'> | null | undefined
): DotNetExecHistoryRefill | null {
  if (!entry || !entry.request || typeof entry.request !== 'object') return null;
  const req = entry.request;
  const panel = (entry.panel ?? '').trim().toLowerCase();
  const action = (entry.action ?? '').trim().toLowerCase();

  if (
    panel === 'assembly' &&
    (action === 'invoke' || action === 'run_main' || action === 'inspect')
  ) {
    const rawParent = req.parent as
      | { kind?: string; bundle_id?: string; bundle_ids?: string[] }
      | undefined;
    const kindRaw = (rawParent?.kind ?? '').trim().toLowerCase();
    const parentKind: DotNetExecParentKind =
      kindRaw === 'bcl_only' || kindRaw === 'bundle' ? kindRaw : 'target_default';
    const bundleIds = parseDotNetIdList(rawParent?.bundle_id ?? '', rawParent?.bundle_ids);
    const rawTimeout = Number(req.timeout_ms);
    return {
      kind: 'assembly_invoke',
      targetPanel: 'assembly',
      asmId: asString(req.asm_id),
      typeName: asString(req.type_name),
      method: asString(req.method) || (action === 'run_main' ? 'Main' : ''),
      argsText: asStringArray(req.args).join('\n'),
      timeoutMs: Number.isFinite(rawTimeout) && rawTimeout > 0 ? String(rawTimeout) : '15000',
      payloadB64: asString(req.payload_base64) || undefined,
      payloadHex: asString(req.payload_hex) || undefined,
      artifactId: asString(req.artifact_id) || undefined,
      parentKind,
      bundleIds,
    };
  }

  if (panel === 'snippet' && (action === 'compile' || action === 'run')) {
    const mode = asString(req.mode).toLowerCase() === 'class' ? 'class' : 'body';
    const source =
      mode === 'body' ? asString(req.body || req.source) : asString(req.source || req.body);
    if (!source.trim()) return null;
    const rawTimeout = Number(req.exec_timeout_ms ?? req.timeout_ms);
    return {
      kind: 'snippet_run',
      targetPanel: 'snippet',
      mode,
      source,
      importsText: asStringArray(req.imports).join('\n'),
      referencesText: asStringArray(req.references).join('\n'),
      includeAppReferences: Boolean(req.include_app_references),
      method: asString(req.method),
      argsText: asStringArray(req.args).join('\n'),
      paramsText: formatParamsForEditor(req.params),
      timeoutMs: Number.isFinite(rawTimeout) && rawTimeout > 0 ? String(rawTimeout) : '10000',
    };
  }

  if (panel === 'bundle' && (action === 'invoke' || action === 'run_main')) {
    const bundleId = asString(req.bundle_id);
    if (!bundleId) return null;
    return {
      kind: 'bundle_invoke',
      targetPanel: 'bundle',
      bundleId,
      assemblyName: asString(req.assembly_name),
      typeName: asString(req.type_name),
      method: asString(req.method) || (action === 'run_main' ? 'Main' : ''),
      argsText: asStringArray(req.args).join('\n'),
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
