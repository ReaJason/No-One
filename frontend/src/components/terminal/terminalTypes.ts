import type { AppError } from '@/api';
import type {
  CmdExecBackend,
  CmdExecEncoding,
  CmdExecHistoryEntry,
  CmdExecResponse,
  CommandPrivilege,
  RuntimeType,
} from '@/types';

export type TerminalShell = 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';
export type TerminalEncoding = CmdExecEncoding;

export interface TerminalTranscriptEntry {
  id: number;
  cmd: string;
  cwdBefore: string;
  cwdAfter?: string;
  timestamp: string;
  response?: CmdExecResponse;
  error?: string;
  errorCode?: string;
  errorInfo?: AppError;
  privilege?: CommandPrivilege;
  aborted?: boolean;
}

export interface ActiveExecutionState {
  id: number;
  cmd: string;
  cwdBefore: string;
  promptUser: string;
  startedAt: number;
  timeoutMs: number;
  shell: TerminalShell;
}

export interface TerminalSessionState {
  loadedSiteId?: string;
  cwd: string;
  shell: TerminalShell;
  shellPath: string;
  commandTemplate: string;
  encoding: TerminalEncoding;
  backend: CmdExecBackend;
  timeoutMs: number;
  entries: TerminalTranscriptEntry[];
  clearAnchorIndex: number;
  history: string[];
  nextEntryId: number;
}

export function createInitialTerminalSession(defaultCwd = ''): TerminalSessionState {
  return {
    loadedSiteId: undefined,
    cwd: defaultCwd,
    shell: 'auto',
    shellPath: '',
    commandTemplate: '',
    encoding: 'auto',
    backend: 'auto',
    timeoutMs: 10000,
    entries: [],
    clearAnchorIndex: 0,
    history: [],
    nextEntryId: 1,
  };
}

function formatHistoryTimestamp(iso: string): string {
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  const now = new Date();
  const sameDay =
    parsed.getFullYear() === now.getFullYear() &&
    parsed.getMonth() === now.getMonth() &&
    parsed.getDate() === now.getDate();
  if (sameDay) return parsed.toLocaleTimeString();
  const mm = String(parsed.getMonth() + 1).padStart(2, '0');
  const dd = String(parsed.getDate()).padStart(2, '0');
  return `${mm}/${dd} ${parsed.toLocaleTimeString()}`;
}

function extractErrorCode(message?: string): string | undefined {
  if (!message) return undefined;
  const match = message.match(/^([a-z][a-z0-9_]*):\s/);
  return match?.[1];
}

export function mapHistoryEntries(
  items: CmdExecHistoryEntry[],
  startId: number
): {
  entries: TerminalTranscriptEntry[];
  history: string[];
  lastCwd: string;
  nextEntryId: number;
} {
  let nextId = startId;
  const mapped: TerminalTranscriptEntry[] = [];
  const cmdHistory: string[] = [];
  let lastCwd = '';
  for (const item of items) {
    const id = nextId++;
    const cwdBefore = item.cwd_before || item.cwd_after || '';
    const cwdAfter = item.cwd_after || undefined;
    if (item.cwd_after) {
      lastCwd = item.cwd_after;
    } else if (item.cwd_before) {
      lastCwd = item.cwd_before;
    }
    if (item.cmd && cmdHistory[cmdHistory.length - 1] !== item.cmd) {
      cmdHistory.push(item.cmd);
    }
    const base: TerminalTranscriptEntry = {
      id,
      cmd: item.cmd,
      cwdBefore,
      cwdAfter,
      timestamp: formatHistoryTimestamp(item.created_at),
    };
    if (item.privilege) {
      base.privilege = item.privilege;
    }
    if (item.error_message) {
      base.error = item.error_message;
      base.errorCode = extractErrorCode(item.error_message);
    } else {
      base.response = {
        exit_code: item.exit_code ?? 0,
        stdout: item.stdout || '',
        stderr: item.stderr || '',
        cwd: item.cwd_after || item.cwd_before || '',
        backend: item.backend || '',
        fallback_reason: item.fallback_reason || undefined,
        encoding: item.encoding || undefined,
        duration_ms: item.duration_ms ?? 0,
        truncated: Boolean(item.truncated),
        timed_out: Boolean(item.timed_out),
      };
    }
    mapped.push(base);
  }
  return {
    entries: mapped,
    history: cmdHistory.slice(-100),
    lastCwd,
    nextEntryId: nextId,
  };
}

export const ORPHAN_UP_DEDUPE_MS = 120;

const PRIVILEGE_RECOVERY_CODES = new Set([
  'capability_expired',
  'token_stale',
  'executor_lost',
  'elevation_required',
]);

export function isPrivilegeRecoveryCode(code?: string): boolean {
  return Boolean(code && PRIVILEGE_RECOVERY_CODES.has(code));
}

export interface CommandPreset {
  label?: string;
  labelKey?: 'term.preset_id_uname' | 'term.preset_os_release';
  cmd: string;
}

export const COMMON_POSIX_PRESETS: CommandPreset[] = [
  { labelKey: 'term.preset_id_uname', cmd: 'id && uname -a' },
  { label: 'ps aux', cmd: 'ps aux' },
  { label: 'df -h', cmd: 'df -h' },
  { label: 'ls -la', cmd: 'ls -la' },
];

export const COMMON_WINDOWS_PRESETS: CommandPreset[] = [
  { label: 'whoami', cmd: 'whoami && ver' },
  { label: 'tasklist', cmd: 'tasklist' },
  { label: 'dir', cmd: 'dir' },
  { label: 'ipconfig', cmd: 'ipconfig' },
];

export const RUNTIME_PRESETS: Record<RuntimeType, CommandPreset[]> = {
  php: [
    { label: 'php -v', cmd: 'php -v' },
    { label: 'php -m', cmd: 'php -m' },
  ],
  java: [
    { label: 'java -version', cmd: 'java -version' },
    { label: 'jps -v', cmd: 'jps -v' },
  ],
  dotnet: [{ label: 'dotnet --info', cmd: 'dotnet --info' }],
  nodejs: [
    { label: 'node -v', cmd: 'node -v' },
    { label: 'process.cwd', cmd: 'node -e "console.log(process.cwd())"' },
  ],
  asp: [],
};

export const SHORTCUT_LEGEND = [
  { keys: 'Enter', labelKey: 'term.shortcut_run' as const },
  { keys: 'Shift+Enter', labelKey: 'term.shortcut_newline' as const },
  { keys: '↑ / ↓', labelKey: 'term.shortcut_history' as const },
  { keys: 'Ctrl+L', labelKey: 'term.shortcut_clear' as const },
  { keys: 'Ctrl+C / Esc', labelKey: 'term.shortcut_abort' as const },
  { keys: '⌘ / Ctrl+F', labelKey: 'term.shortcut_filter' as const },
] as const;

export const ABORT_SHORTCUT = 'Ctrl+C';

export const SHELL_DISPLAY: Record<TerminalShell, string> = {
  auto: 'Auto',
  sh: '/bin/sh',
  bash: '/bin/bash',
  cmd: 'cmd.exe',
  powershell: 'PowerShell',
};
