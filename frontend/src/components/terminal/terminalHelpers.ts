import type {
  CmdExecBackend,
  CmdExecEncoding,
  CmdExecResponse,
  CommandIdentity,
  CommandPrivilege,
  PrivilegePreferences,
  PrivilegeView,
  RuntimeType,
} from '@/types';

export const COMMAND_TEMPLATE_PLACEHOLDER = '{{command}}';
export const COMMAND_TEMPLATE_ALIAS_PLACEHOLDER = '{{cmd}}';
export const MAX_COMMAND_TEMPLATE_BYTES = 8192;
export const MAX_SHELL_PATH_BYTES = 1024;

export type CommandTemplateValidation = 'ok' | 'missing_placeholder' | 'too_long';
export type ShellPathValidation = 'ok' | 'not_absolute' | 'control_character' | 'too_long';

export function validateCommandTemplateInput(template: string): CommandTemplateValidation {
  if (new TextEncoder().encode(template).length > MAX_COMMAND_TEMPLATE_BYTES) {
    return 'too_long';
  }
  if (template.trim() === '') return 'ok';
  if (
    !template.includes(COMMAND_TEMPLATE_PLACEHOLDER) &&
    !template.includes(COMMAND_TEMPLATE_ALIAS_PLACEHOLDER)
  ) {
    return 'missing_placeholder';
  }
  return 'ok';
}

export function validateShellPathInput(path: string): ShellPathValidation {
  const trimmed = path.trim();
  if (trimmed === '') return 'ok';
  if (new TextEncoder().encode(trimmed).length > MAX_SHELL_PATH_BYTES) return 'too_long';
  for (let i = 0; i < path.length; i++) {
    const code = path.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return 'control_character';
  }
  if (!trimmed.startsWith('/') || trimmed === '/') return 'not_absolute';
  return 'ok';
}

export function hasCommandTemplatePlaceholder(template: string): boolean {
  return (
    template.includes(COMMAND_TEMPLATE_PLACEHOLDER) ||
    template.includes(COMMAND_TEMPLATE_ALIAS_PLACEHOLDER)
  );
}

export interface ExportableTerminalEntry {
  cmd: string;
  cwdBefore: string;
  cwdAfter?: string;
  timestamp: string;
  response?: CmdExecResponse;
  error?: string;
  errorCode?: string;
  privilege?: CommandPrivilege;
  aborted?: boolean;
}

const ENCODING_LABELS = {
  'utf-8': 'UTF-8',
  gbk: 'GBK',
  gb18030: 'GB18030',
  big5: 'Big5',
  shift_jis: 'Shift_JIS',
  'euc-kr': 'EUC-KR',
  'utf-16le': 'UTF-16LE',
  'utf-16be': 'UTF-16BE',
  'windows-1252': 'Windows-1252',
  'windows-1251': 'Windows-1251',
  'windows-1250': 'Windows-1250',
  ibm850: 'CP850',
  ibm866: 'CP866',
  ibm437: 'CP437',
} satisfies Record<string, string>;

const BACKEND_LABELS = {
  auto: 'Auto',
  process_builder: 'Java ProcessBuilder',
  processbuilder: 'Java ProcessBuilder',
  fork_and_exec: 'Java fork_and_exec',
  jna: 'Java JNA',
  ffm: 'Java FFM',
  native_helper: 'Native Helper',
  runtime_exec: 'Java Runtime.exec',
  proc_open: 'PHP proc_open',
  popen: 'PHP popen',
  exec: 'PHP exec',
  shell_exec: 'PHP shell_exec',
  passthru: 'PHP passthru',
  system: 'PHP system',
  child_process: 'Node.js child_process',
  process_start: '.NET Process.Start',
} satisfies Record<string, string>;

export function formatEncodingLabel(enc?: string): string {
  if (!enc) return '';
  const key = enc.toLowerCase();
  return key in ENCODING_LABELS
    ? ENCODING_LABELS[key as keyof typeof ENCODING_LABELS]
    : enc.toUpperCase();
}

export function formatBackendLabel(backend?: string): string {
  if (!backend) return '';
  const key = backend.trim().toLowerCase();
  return key in BACKEND_LABELS ? BACKEND_LABELS[key as keyof typeof BACKEND_LABELS] : backend;
}

export function formatTerminalPromptContext(username: string | undefined, cwd: string): string {
  const user = username?.trim() || '';
  const path = cwd.trim() || '~';
  return user ? `${user}@${path}` : path;
}

export function resolveHistoryPromptUsername(
  privilege: Pick<CommandPrivilege, 'identity_label' | 'elevated' | 'executor_kind'> | undefined,
  originalUsername: string,
  elevatedUsername: string
): string {
  const label = privilege?.identity_label?.trim();
  if (label) return label;
  if (!privilege?.elevated) return originalUsername.trim();
  const elevated = elevatedUsername.trim();
  if (elevated) return elevated;
  if (privilege.executor_kind === 'windows_token') return 'NT AUTHORITY\\SYSTEM';
  return originalUsername.trim();
}

export function resolveCommandIdentity(
  privilegeEnabled: boolean,
  view?: Pick<PrivilegeView, 'status'> | null,
  preferences?: Pick<PrivilegePreferences, 'command_identity'> | null
): CommandIdentity {
  if (!privilegeEnabled || view?.status !== 'elevated') return 'original';
  return preferences?.command_identity === 'elevated' ? 'elevated' : 'original';
}

export function formatTranscriptExport(entries: ExportableTerminalEntry[]): string {
  return entries
    .map((e) => {
      const cwdPart =
        e.cwdAfter && e.cwdAfter !== e.cwdBefore
          ? `${e.cwdBefore || '~'} -> ${e.cwdAfter}`
          : e.cwdBefore || '~';
      const metaParts: string[] = [];
      if (e.aborted) {
        metaParts.push('status=aborted');
      } else if (e.error) {
        metaParts.push('status=error');
        if (e.errorCode) metaParts.push(`code=${e.errorCode}`);
      } else if (e.response) {
        metaParts.push(e.response.timed_out ? 'status=timeout' : `exit=${e.response.exit_code}`);
        metaParts.push(`duration=${e.response.duration_ms}ms`);
        if (e.response.backend) metaParts.push(`backend=${e.response.backend}`);
        if (e.response.encoding)
          metaParts.push(`encoding=${formatEncodingLabel(e.response.encoding)}`);
        if (e.response.truncated) metaParts.push('truncated=true');
      }
      const privilege = e.privilege ?? e.response?.privilege;
      if (privilege) {
        const effective = privilege.elevated
          ? 'elevated'
          : privilege.effective_identity || privilege.requested_identity;
        metaParts.push(`identity=${effective}`);
        if (privilege.elevated) metaParts.push('elevated=true');
        if (privilege.scope) metaParts.push(`scope=${privilege.scope}`);
        if (privilege.executor_kind) metaParts.push(`executor=${privilege.executor_kind}`);
      }
      const metaSuffix = metaParts.length > 0 ? `  # ${metaParts.join(' | ')}` : '';
      const header = `[${e.timestamp}] ${cwdPart} $ ${e.cmd}${metaSuffix}`;
      if (e.aborted) return `${header}\nABORTED: ${e.error || 'cancelled locally'}`;
      if (e.error) return `${header}\nERROR: ${e.error}`;
      const sections: string[] = [];
      if (e.response?.stdout) sections.push(e.response.stdout.replace(/\n$/, ''));
      if (e.response?.stderr) sections.push(`[stderr]\n${e.response.stderr.replace(/\n$/, '')}`);
      if (e.response?.truncated) sections.push('[truncated at safety cap]');
      return sections.length > 0 ? `${header}\n${sections.join('\n')}` : header;
    })
    .join('\n\n');
}

export function stepHistoryUp(
  history: string[],
  currentIdx: number,
  currentInput: string,
  savedDraft: string
): { nextIdx: number; nextInput: string; nextDraft: string } | null {
  if (history.length === 0) return null;
  if (currentIdx < 0) {
    const nextIdx = history.length - 1;
    return {
      nextIdx,
      nextInput: history[nextIdx] || '',
      nextDraft: currentInput,
    };
  }
  const nextIdx = Math.max(0, currentIdx - 1);
  return {
    nextIdx,
    nextInput: history[nextIdx] || '',
    nextDraft: savedDraft,
  };
}

export function stepHistoryDown(
  history: string[],
  currentIdx: number,
  savedDraft: string
): { nextIdx: number; nextInput: string } | null {
  if (currentIdx < 0) return null;
  if (currentIdx >= history.length - 1) {
    return {
      nextIdx: -1,
      nextInput: savedDraft,
    };
  }
  const nextIdx = currentIdx + 1;
  return {
    nextIdx,
    nextInput: history[nextIdx] || '',
  };
}

export function isCursorOnFirstLine(value: string, selectionStart: number | null): boolean {
  if (selectionStart === null) return true;
  return !value.slice(0, selectionStart).includes('\n');
}

export function isCursorOnLastLine(value: string, selectionEnd: number | null): boolean {
  if (selectionEnd === null) return true;
  return !value.slice(selectionEnd).includes('\n');
}

export function getSupportedCmdExecBackends(runtime: RuntimeType): readonly CmdExecBackend[] {
  if (runtime === 'java') {
    return ['auto', 'process_builder', 'fork_and_exec', 'jna', 'ffm', 'native_helper'];
  }
  if (runtime === 'dotnet') {
    return ['auto', 'native_helper'];
  }
  return ['auto'];
}

export function formatPtyErrorMessage(
  errorCode: string | undefined,
  errorText: string | undefined,
  fallback: string
): string {
  const code = errorCode?.trim() || '';
  const msg = errorText?.trim() || '';
  if (!code && !msg) return fallback;
  if (!code) return msg;
  if (!msg) return code;
  const escapedCode = code.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const dupPrefixRe = new RegExp(`^(?:${escapedCode}\\s*:\\s*)+`, 'i');
  const cleanedMsg = msg.replace(dupPrefixRe, '').trim();
  return cleanedMsg ? `${code}: ${cleanedMsg}` : code;
}

export function resolvePtyOutputCharset(
  ptyMode: string | undefined,
  configuredEncoding: CmdExecEncoding | undefined,
  runtimeCharset: string | undefined
): string {
  const enc = configuredEncoding?.trim().toLowerCase();
  if (enc && enc !== 'auto') {
    return enc === 'gbk' ? 'gb18030' : enc;
  }
  const isPipe = ptyMode === 'pipe' || ptyMode === 'pipe_fallback';
  if (!isPipe) return 'utf-8';
  const raw = runtimeCharset?.trim().toLowerCase() || '';
  if (!raw || raw === 'utf-8' || raw === 'utf8') return 'utf-8';
  if (
    raw === 'gbk' ||
    raw === 'gb2312' ||
    raw === 'gb18030' ||
    raw === 'cp936' ||
    raw === 'ms936' ||
    raw === 'x-mswin-936'
  ) {
    return 'gb18030';
  }
  if (raw === 'big5' || raw === 'cp950') return 'big5';
  if (raw === 'shift_jis' || raw === 'sjis' || raw === 'cp932' || raw === 'ms932') {
    return 'shift_jis';
  }
  if (raw === 'euc-kr' || raw === 'cp949') return 'euc-kr';
  if (raw === 'windows-1252' || raw === 'cp1252') return 'windows-1252';
  return raw;
}
