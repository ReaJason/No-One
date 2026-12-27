import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  CommandLineIcon,
  Copy01Icon,
  Database01Icon,
  Download01Icon,
  EraserIcon,
  FolderArchiveIcon,
  Folder01Icon,
  FolderOpenIcon,
  HelpCircleIcon,
  PencilEdit01Icon,
  PlayIcon,
  RefreshIcon,
  Search01Icon,
  SlidersHorizontalIcon,
  StopIcon,
  TextWrapIcon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, ApiError, formatErrorHint } from '@/api';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { TerminalWireframe } from '@/components/empty/EmptyWireframes';
import { PrivilegeBar } from '@/components/PrivilegeBar';
import { TerminalIdentitySelector } from '@/components/TerminalIdentitySelector';
import {
  CodeOperationsDialog,
  type CodeOperationCompletion,
  type TerminalCodeOperation,
} from '@/components/terminal/CodeOperationsDialog';
import { PtyTerminalPane } from '@/components/terminal/PtyTerminalPane';
import {
  formatBackendLabel,
  formatEncodingLabel,
  formatTerminalPromptContext,
  formatTranscriptExport,
  isCursorOnFirstLine,
  isCursorOnLastLine,
  resolveCommandIdentity,
  resolveHistoryPromptUsername,
  stepHistoryDown,
  stepHistoryUp,
} from '@/components/terminal/terminalHelpers';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
  InputGroupTextarea,
} from '@/components/ui/input-group';
import { Input } from '@/components/ui/input';
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import {
  ScrollArea,
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollLandmark,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useSitePrivilege } from '@/hooks/useSitePrivilege';
import { useOnTabActiveChange, useTabActiveRef } from '@/hooks/useTabActive';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { OPSEC_STATUS_CHANGED_EVENT, notifyOpsecStatusChanged } from '@/lib/opsec';
import { saveFileWithPicker } from '@/lib/saveFile';
import { extractSentencePreview, getEffectiveCssZoom } from '@/lib/scrollManager';
import {
  validateCommandTemplateInput,
  validateShellPathInput,
  type CommandTemplateValidation,
  type ShellPathValidation,
} from '@/components/terminal/terminalHelpers';
import type {
  CmdExecBackend,
  CommandIdentity,
  CommandPrivilege,
  CmdExecEncoding,
  CmdExecHistoryEntry,
  CmdExecResponse,
  RuntimeType,
  Site,
  SiteTerminalPreferences,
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
  privilege?: CommandPrivilege;
  aborted?: boolean;
}

interface ActiveExecutionState {
  id: number;
  cmd: string;
  cwdBefore: string;
  promptUser: string;
  startedAt: number;
  timeoutMs: number;
  shell: TerminalShell;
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

function mapHistoryEntries(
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

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteTerminalPreferences;
  onUpdatePreferences?: (patch: SiteTerminalPreferences) => void;
  defaultCwd?: string;
  initialCwdTarget?: { cwd: string; nonce: number } | null;
  osFamily?: string;
  username?: string;
  onOpenPathInFiles?: (path: string) => void;
  session?: TerminalSessionState;
  onSessionChange?: (next: TerminalSessionState) => void;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

function buildEmptyActions(
  first: EmptyAction | false | undefined,
  second?: EmptyAction | false
): EmptyStateProps['actions'] {
  if (first && second) return [first, second];
  if (first) return [first];
  if (second) return [second];
  return undefined;
}

const ORPHAN_UP_DEDUPE_MS = 120;
const PRIVILEGE_RECOVERY_CODES = new Set([
  'capability_expired',
  'token_stale',
  'executor_lost',
  'elevation_required',
]);

function isPrivilegeRecoveryCode(code?: string): boolean {
  return Boolean(code && PRIVILEGE_RECOVERY_CODES.has(code));
}

interface CommandPreset {
  label?: string;
  labelKey?: 'term.preset_id_uname' | 'term.preset_os_release';
  cmd: string;
}

const COMMON_POSIX_PRESETS: CommandPreset[] = [
  { labelKey: 'term.preset_id_uname', cmd: 'id && uname -a' },
  { label: 'ps aux', cmd: 'ps aux' },
  { label: 'df -h', cmd: 'df -h' },
  { label: 'ls -la', cmd: 'ls -la' },
];

const COMMON_WINDOWS_PRESETS: CommandPreset[] = [
  { label: 'whoami', cmd: 'whoami && ver' },
  { label: 'tasklist', cmd: 'tasklist' },
  { label: 'dir', cmd: 'dir' },
  { label: 'ipconfig', cmd: 'ipconfig' },
];

const RUNTIME_PRESETS: Record<RuntimeType, CommandPreset[]> = {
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

const SHORTCUT_LEGEND = [
  { keys: 'Enter', labelKey: 'term.shortcut_run' as const },
  { keys: 'Shift+Enter', labelKey: 'term.shortcut_newline' as const },
  { keys: '↑ / ↓', labelKey: 'term.shortcut_history' as const },
  { keys: 'Ctrl+L', labelKey: 'term.shortcut_clear' as const },
  { keys: 'Ctrl+C / Esc', labelKey: 'term.shortcut_abort' as const },
  { keys: '⌘ / Ctrl+F', labelKey: 'term.shortcut_filter' as const },
] as const;

const ABORT_SHORTCUT = 'Ctrl+C';

const SHELL_DISPLAY: Record<TerminalShell, string> = {
  auto: 'Auto',
  sh: '/bin/sh',
  bash: '/bin/bash',
  cmd: 'cmd.exe',
  powershell: 'PowerShell',
};

export const TerminalView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  defaultCwd = '',
  initialCwdTarget = null,
  osFamily = '',
  username = '',
  onOpenPathInFiles,
  session,
  onSessionChange,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const isActiveRef = useTabActiveRef('terminal');
  const { t } = useI18n();
  const isWindowsTarget = osFamily.toLowerCase() === 'windows';
  const privilegeEnabled =
    !offlineCachedMode &&
    !site.archived_at &&
    (site.runtime === 'dotnet' || (site.runtime === 'java' && isWindowsTarget));
  const privilegeController = useSitePrivilege(site.id, privilegeEnabled);
  const ptyHostTrack = site.capabilities?.capabilities?.host_track || '';
  const ptyStreamCapable = useMemo(() => {
    if (site.runtime === 'php' || site.runtime === 'asp') return false;
    const caps = site.capabilities?.capabilities;
    if (!caps) return true;
    if (!caps.memory_resident) return false;
    if (!caps.websocket_upgrade && !caps.http2_trailers && !caps.chunked_streaming) return false;
    return true;
  }, [site.runtime, site.capabilities]);
  const [terminalMode, setTerminalMode] = useState<'command' | 'pty'>('command');
  const [cwd, setCwd] = useState(
    () => initialCwdTarget?.cwd || session?.cwd || preferences?.cwd || defaultCwd
  );
  const [editingCwd, setEditingCwd] = useState(false);
  const [cwdDraft, setCwdDraft] = useState('');
  const [cmdInput, setCmdInput] = useState('');
  const [outputFilter, setOutputFilter] = useState('');
  const [shell, setShell] = useState<TerminalShell>(
    () => preferences?.shell ?? session?.shell ?? 'auto'
  );
  const [shellPath, setShellPath] = useState(
    () => preferences?.shell_path ?? session?.shellPath ?? ''
  );
  const [commandTemplate, setCommandTemplate] = useState(
    () => preferences?.command_template ?? session?.commandTemplate ?? ''
  );
  const [shellPathError, setShellPathError] = useState<ShellPathValidation>('ok');
  const [templateError, setTemplateError] = useState<CommandTemplateValidation>('ok');
  const [encoding, setEncoding] = useState<TerminalEncoding>(
    () => preferences?.encoding ?? session?.encoding ?? 'auto'
  );
  const [backend, setBackend] = useState<CmdExecBackend>(
    () => preferences?.backend ?? session?.backend ?? 'auto'
  );
  const [timeoutMs, setTimeoutMs] = useState(
    () => preferences?.timeout_ms ?? session?.timeoutMs ?? 10000
  );
  const [wrapLines, setWrapLines] = useState(() => preferences?.wrap_lines ?? false);
  const [optionsOpen, setOptionsOpen] = useState(false);
  const [codeOperation, setCodeOperation] = useState<TerminalCodeOperation | null>(null);
  const [helpOpen, setHelpOpen] = useState(false);
  const [running, setRunning] = useState(false);
  const [privilegeRetryEntryId, setPrivilegeRetryEntryId] = useState<number | null>(null);
  const [activeExecution, setActiveExecution] = useState<ActiveExecutionState | null>(null);
  const [elapsedMs, setElapsedMs] = useState(0);
  const showRunSpinner = useDelayedLoading(running);
  const [entries, setEntries] = useState<TerminalTranscriptEntry[]>(() => session?.entries || []);
  const [clearAnchorIndex, setClearAnchorIndex] = useState<number>(
    () => session?.clearAnchorIndex || 0
  );
  const [clearNonce, setClearNonce] = useState(0);
  const [screenViewportHeight, setScreenViewportHeight] = useState(320);
  const [loadedSiteId, setLoadedSiteId] = useState<string | undefined>(() => session?.loadedSiteId);
  const [historyLoading, setHistoryLoading] = useState(
    () =>
      (!site.archived_at || offlineCachedMode) &&
      site.runtime !== 'asp' &&
      session?.loadedSiteId !== site.id
  );
  const [history, setHistory] = useState<string[]>(() => session?.history || []);
  const [historyIdx, setHistoryIdx] = useState<number>(-1);
  const [liveAnnouncement, setLiveAnnouncement] = useState('');
  const [opsecEnabled, setOpsecEnabled] = useState(true);
  const [opsecDisabling, setOpsecDisabling] = useState(false);
  const [blockedCommand, setBlockedCommand] = useState<{
    cmd: string;
    identity: CommandIdentity;
  } | null>(null);

  useEffect(() => {
    let active = true;
    api
      .getOpsecStatus()
      .then((status) => {
        if (active) setOpsecEnabled(status.enabled);
      })
      .catch(() => {
        // Default to enabled when the setting cannot be read.
      });
    const onStatusChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ enabled?: boolean }>).detail;
      if (typeof detail?.enabled === 'boolean') setOpsecEnabled(detail.enabled);
    };
    window.addEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
    return () => {
      active = false;
      window.removeEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
    };
  }, []);

  useEffect(() => {
    if (!opsecEnabled) {
      setBlockedCommand(null);
    }
  }, [opsecEnabled]);

  const entryIdRef = useRef(session?.nextEntryId || 1);
  const execAbortRef = useRef<AbortController | null>(null);
  const draftBeforeHistoryRef = useRef('');
  const prevSiteIdRef = useRef(site.id);
  const preferencesRef = useRef(preferences);
  preferencesRef.current = preferences;
  const onUpdatePreferencesRef = useRef(onUpdatePreferences);
  onUpdatePreferencesRef.current = onUpdatePreferences;
  const onSessionChangeRef = useRef(onSessionChange);
  onSessionChangeRef.current = onSessionChange;
  const runningRef = useRef(false);
  const wasRunningRef = useRef(false);
  const windowMouseDownRef = useRef(false);
  const lastOrphanUpAtRef = useRef(0);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const currentScreenRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const filterInputRef = useRef<HTMLInputElement | null>(null);
  const cwdInputRef = useRef<HTMLInputElement | null>(null);
  const lastClearNonceRef = useRef(0);
  const lastCwdTargetNonceRef = useRef<number | null>(null);
  const pendingTargetCwdRef = useRef<string | null>(initialCwdTarget?.cwd ?? null);
  const identity = resolveCommandIdentity(
    privilegeEnabled,
    privilegeController.view,
    privilegeController.preferences
  );

  useEffect(() => {
    if (prevSiteIdRef.current === site.id) return;
    prevSiteIdRef.current = site.id;
    const nextPrefs = preferencesRef.current;
    setEntries([]);
    setClearAnchorIndex(0);
    setClearNonce(0);
    setLoadedSiteId(undefined);
    setHistory([]);
    setHistoryIdx(-1);
    draftBeforeHistoryRef.current = '';
    setCmdInput('');
    setCwd(nextPrefs?.cwd || defaultCwd);
    setEditingCwd(false);
    setShell(nextPrefs?.shell ?? 'auto');
    setShellPath(nextPrefs?.shell_path ?? '');
    setCommandTemplate(nextPrefs?.command_template ?? '');
    setShellPathError('ok');
    setTemplateError('ok');
    setEncoding(nextPrefs?.encoding ?? 'auto');
    setBackend(nextPrefs?.backend ?? 'auto');
    setTimeoutMs(nextPrefs?.timeout_ms ?? 10000);
    setTerminalMode('command');
    setWrapLines(nextPrefs?.wrap_lines ?? false);
    setActiveExecution(null);
    setElapsedMs(0);
    setPrivilegeRetryEntryId(null);
    setBlockedCommand(null);
    entryIdRef.current = 1;
  }, [site.id, defaultCwd]);

  useEffect(() => {
    if (preferences?.shell !== undefined) {
      setShell(preferences.shell);
    }
  }, [preferences?.shell]);

  useEffect(() => {
    if (preferences?.shell_path !== undefined) {
      setShellPath(preferences.shell_path);
    }
  }, [preferences?.shell_path]);

  useEffect(() => {
    if (preferences?.command_template !== undefined) {
      setCommandTemplate(preferences.command_template);
    }
  }, [preferences?.command_template]);

  useEffect(() => {
    if (preferences?.encoding !== undefined) {
      setEncoding(preferences.encoding);
    }
  }, [preferences?.encoding]);

  useEffect(() => {
    if (preferences?.backend !== undefined) {
      setBackend(preferences.backend);
    }
  }, [preferences?.backend]);

  useEffect(() => {
    if (preferences?.timeout_ms !== undefined) {
      setTimeoutMs(preferences.timeout_ms);
    }
  }, [preferences?.timeout_ms]);

  useEffect(() => {
    if (preferences?.wrap_lines !== undefined) {
      setWrapLines(preferences.wrap_lines);
    }
  }, [preferences?.wrap_lines]);

  useEffect(() => {
    if (preferences?.cwd === undefined) return;
    if (pendingTargetCwdRef.current !== null) {
      if (preferences.cwd === pendingTargetCwdRef.current) {
        pendingTargetCwdRef.current = null;
      }
      return;
    }
    setCwd(preferences.cwd || defaultCwd);
  }, [preferences?.cwd, defaultCwd]);

  useEffect(() => {
    if (!initialCwdTarget?.cwd || lastCwdTargetNonceRef.current === initialCwdTarget.nonce) return;
    lastCwdTargetNonceRef.current = initialCwdTarget.nonce;
    pendingTargetCwdRef.current = initialCwdTarget.cwd;
    setCwd(initialCwdTarget.cwd);
    setEditingCwd(false);
    onUpdatePreferencesRef.current?.({ cwd: initialCwdTarget.cwd });
    window.setTimeout(() => {
      inputRef.current?.focus();
    }, 0);
  }, [initialCwdTarget]);

  useEffect(() => {
    if ((site.archived_at && !offlineCachedMode) || site.runtime === 'asp') {
      setHistoryLoading(false);
      return;
    }
    if (loadedSiteId === site.id) {
      setHistoryLoading(false);
      return;
    }
    let cancelled = false;
    setHistoryLoading(true);
    void api
      .listCmdExecHistory(site.id)
      .then((res) => {
        if (cancelled) return;
        const mapped = mapHistoryEntries(res.entries || [], 1);
        setEntries((prev) => {
          if (prev.length === 0) {
            entryIdRef.current = mapped.nextEntryId;
            return mapped.entries;
          }
          let nextId = mapped.nextEntryId;
          const appended = prev.map((e) => ({ ...e, id: nextId++ }));
          entryIdRef.current = nextId;
          return [...mapped.entries, ...appended];
        });
        setHistory((prev) => {
          const merged = [...mapped.history];
          for (const item of prev) {
            if (merged[merged.length - 1] !== item) merged.push(item);
          }
          return merged.slice(-100);
        });
        if (mapped.lastCwd && preferencesRef.current?.cwd === undefined) {
          setCwd((prev) => (!prev || prev === defaultCwd ? mapped.lastCwd : prev));
        }
        setLoadedSiteId(site.id);
      })
      .catch(() => {
        if (!cancelled) {
          setLoadedSiteId(site.id);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setHistoryLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [site.id, site.archived_at, site.runtime, offlineCachedMode, loadedSiteId, defaultCwd]);

  useEffect(() => {
    onSessionChangeRef.current?.({
      loadedSiteId,
      cwd,
      shell,
      shellPath,
      commandTemplate,
      encoding,
      backend,
      timeoutMs,
      entries,
      clearAnchorIndex,
      history,
      nextEntryId: entryIdRef.current,
    });
  }, [
    loadedSiteId,
    cwd,
    shell,
    shellPath,
    commandTemplate,
    encoding,
    backend,
    timeoutMs,
    entries,
    clearAnchorIndex,
    history,
  ]);

  useEffect(() => {
    if (!cwd && defaultCwd) {
      setCwd(defaultCwd);
    }
  }, [defaultCwd, cwd]);

  useEffect(() => {
    if (!activeExecution) {
      setElapsedMs(0);
      return;
    }
    setElapsedMs(Date.now() - activeExecution.startedAt);
    const timer = window.setInterval(() => {
      setElapsedMs(Date.now() - activeExecution.startedAt);
    }, 100);
    return () => window.clearInterval(timer);
  }, [activeExecution]);

  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 128)}px`;
  }, [cmdInput]);

  useEffect(() => {
    if (editingCwd) {
      cwdInputRef.current?.focus();
      cwdInputRef.current?.select();
    }
  }, [editingCwd]);

  const measureScreenHeight = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const nextHeight = Math.max(160, el.clientHeight);
    setScreenViewportHeight((prev) => (prev === nextHeight ? prev : nextHeight));
  }, []);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    measureScreenHeight();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => measureScreenHeight());
    observer.observe(el);
    return () => observer.disconnect();
  }, [measureScreenHeight, historyLoading, entries.length]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const raf = requestAnimationFrame(() => {
      if (clearNonce !== lastClearNonceRef.current) {
        lastClearNonceRef.current = clearNonce;
        const screenEl = currentScreenRef.current;
        if (screenEl) {
          el.scrollTop = screenEl.offsetTop;
          return;
        }
      }
      el.scrollTop = el.scrollHeight;
    });
    return () => cancelAnimationFrame(raf);
  }, [entries.length, clearAnchorIndex, clearNonce, running, historyLoading]);

  useEffect(() => {
    // Track primary mouse press across the window so inverted WKWebView sequences
    // (mouseup arriving before mousedown without synthesizing click) can trigger on
    // single click without mistaking a drag-release from another element for a click.
    const onWinMouseDown = (e: MouseEvent) => {
      if (e.button !== 0) return;
      if (performance.now() - lastOrphanUpAtRef.current < ORPHAN_UP_DEDUPE_MS) return;
      windowMouseDownRef.current = true;
    };
    const onWinMouseUp = (e: MouseEvent) => {
      if (e.button === 0) {
        windowMouseDownRef.current = false;
      }
    };
    const resetMouseDown = () => {
      windowMouseDownRef.current = false;
    };
    window.addEventListener('mousedown', onWinMouseDown, true);
    window.addEventListener('mouseup', onWinMouseUp, false);
    window.addEventListener('blur', resetMouseDown);
    return () => {
      window.removeEventListener('mousedown', onWinMouseDown, true);
      window.removeEventListener('mouseup', onWinMouseUp, false);
      window.removeEventListener('blur', resetMouseDown);
    };
  }, []);

  useEffect(() => {
    if (wasRunningRef.current && !running) {
      inputRef.current?.focus({ preventScroll: true });
    }
    wasRunningRef.current = running;
  }, [running]);

  const handleAbortCommand = useCallback(() => {
    execAbortRef.current?.abort();
  }, []);

  useOnTabActiveChange('terminal', (active) => {
    if (!active || offlineCachedMode || site.archived_at || site.runtime === 'asp') return;
    window.requestAnimationFrame(() => {
      inputRef.current?.focus({ preventScroll: true });
    });
  });

  // Capture Ctrl+C / Escape while a command is in-flight even though the prompt textarea is disabled.
  useEffect(() => {
    if (!running) return;
    const onWindowKeyDown = (e: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if (e.ctrlKey && !e.metaKey && !e.altKey && e.key.toLowerCase() === 'c') {
        const selection = window.getSelection()?.toString() || '';
        if (selection.length > 0) return;
        e.preventDefault();
        handleAbortCommand();
        return;
      }
      if (e.key === 'Escape' && !optionsOpen && !helpOpen) {
        e.preventDefault();
        handleAbortCommand();
      }
    };
    window.addEventListener('keydown', onWindowKeyDown);
    return () => window.removeEventListener('keydown', onWindowKeyDown);
  }, [running, isActiveRef, optionsOpen, helpOpen, handleAbortCommand]);

  const presets = useMemo(
    () =>
      [
        ...(isWindowsTarget ? COMMON_WINDOWS_PRESETS : COMMON_POSIX_PRESETS),
        ...(RUNTIME_PRESETS[site.runtime] || []),
      ].map((preset) => ({
        label: preset.labelKey ? t(preset.labelKey) : preset.label || preset.cmd,
        cmd: preset.cmd,
      })),
    [isWindowsTarget, site.runtime, t]
  );

  const displayedEntries = useMemo(() => {
    const q = outputFilter.trim().toLowerCase();
    if (!q) return entries;
    return entries.filter((entry) => {
      const hay = [
        entry.cmd,
        entry.cwdBefore,
        entry.cwdAfter || '',
        entry.error || '',
        entry.response?.stdout || '',
        entry.response?.stderr || '',
        entry.errorCode || '',
        entry.privilege?.requested_identity || '',
        entry.privilege?.effective_identity || '',
        entry.privilege?.scope || '',
      ]
        .join('\n')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [entries, outputFilter]);

  const hasFilter = outputFilter.trim().length > 0;
  const effectiveClearAnchor =
    !hasFilter && clearAnchorIndex > 0 && clearAnchorIndex <= entries.length ? clearAnchorIndex : 0;
  const entriesBeforeClear = effectiveClearAnchor > 0 ? entries.slice(0, effectiveClearAnchor) : [];
  const entriesAfterClear = effectiveClearAnchor > 0 ? entries.slice(effectiveClearAnchor) : [];
  const matchScopeKey = `${outputFilter}\0${displayedEntries.length}`;
  const [activeMatchState, setActiveMatchState] = useState<{ key: string; idx: number }>({
    key: matchScopeKey,
    idx: 0,
  });
  const activeMatchIdx = activeMatchState.key === matchScopeKey ? activeMatchState.idx : 0;
  const [landmarks, setLandmarks] = useState<ScrollLandmark[]>([]);
  const [searchMatches, setSearchMatches] = useState<ScrollSearchMatch[]>([]);

  useEffect(() => {
    const viewport = scrollRef.current;
    if (!viewport) return;

    const collect = () => {
      const cards = Array.from(viewport.querySelectorAll<HTMLElement>('[data-terminal-entry-id]'));
      const totalHeight = Math.max(1, viewport.scrollHeight);
      const vRect = viewport.getBoundingClientRect();
      const zoom = getEffectiveCssZoom();

      const nextLandmarks: ScrollLandmark[] = cards.map((cardEl) => {
        const id = cardEl.getAttribute('data-terminal-entry-id') ?? '';
        const title = cardEl.getAttribute('data-terminal-entry-cmd') ?? '';
        const preview = cardEl.getAttribute('data-terminal-entry-preview') ?? '';
        const tag = cardEl.getAttribute('data-terminal-entry-tag') ?? undefined;
        const cRect = cardEl.getBoundingClientRect();
        const absTop = (cRect.top - vRect.top) / zoom + viewport.scrollTop;
        return {
          id: `term-${id}`,
          ratio: absTop / totalHeight,
          topPx: absTop,
          title,
          preview,
          tag: tag || undefined,
          onSelect: () => {
            scrollElementIntoViewport(viewport, cardEl, { topOffsetPx: 24, durationMs: 320 });
          },
        };
      });
      setLandmarks(nextLandmarks);

      if (hasFilter) {
        const marks = Array.from(
          viewport.querySelectorAll<HTMLElement>('mark[data-scroll-match="true"]')
        );
        marks.forEach((mark, idx) => {
          mark.dataset.activeMatch = idx === activeMatchIdx ? 'true' : 'false';
        });
        const nextMatches = collectDomSearchMatches(
          viewport,
          'mark[data-scroll-match="true"]',
          activeMatchIdx,
          (idx) => setActiveMatchState({ key: matchScopeKey, idx }),
          (el) =>
            el.closest('[data-terminal-match-tag]')?.getAttribute('data-terminal-match-tag') ??
            undefined
        );
        setSearchMatches(nextMatches);
      } else {
        setSearchMatches([]);
      }
    };

    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(viewport);
      if (viewport.firstElementChild) ro.observe(viewport.firstElementChild);
    }
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [displayedEntries, entries, effectiveClearAnchor, hasFilter, activeMatchIdx, matchScopeKey]);

  const jumpToSearchMatch = useCallback(
    (delta: 1 | -1) => {
      const viewport = scrollRef.current;
      if (!viewport || !hasFilter) return;
      const marks = Array.from(
        viewport.querySelectorAll<HTMLElement>('mark[data-scroll-match="true"]')
      );
      if (marks.length === 0) return;
      const nextIdx = (activeMatchIdx + delta + marks.length) % marks.length;
      setActiveMatchState({ key: matchScopeKey, idx: nextIdx });
      const target = marks[nextIdx];
      if (target) {
        scrollElementIntoViewport(viewport, target, { topOffsetPx: 72, durationMs: 240 });
      }
    },
    [activeMatchIdx, hasFilter, matchScopeKey]
  );

  async function handleExportTranscript() {
    if (entries.length === 0) return;
    const text = formatTranscriptExport(entries);
    const safeName = site.name.replace(/[^a-zA-Z0-9._-]+/g, '_');
    const filename = `${safeName}-terminal.log`;
    try {
      const res = await saveFileWithPicker({
        filename,
        content: text,
        encoding: 'utf8',
        contentType: 'text/plain;charset=utf-8',
      });
      if (res.status === 'saved') {
        pushToast(t('term.toast_exported_transcript', { filename }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        data-testid="terminal-archived-notice"
        picture={<TerminalWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.terminal') })}
        description={t('empty.locked_archived_desc')}
        actions={buildEmptyActions(
          onOpenSettings && {
            label: t('empty.open_site_settings'),
            onClick: onOpenSettings,
            variant: 'primary',
          },
          onBackToDiagnostics && {
            label: t('empty.back_to_diagnostics'),
            onClick: onBackToDiagnostics,
            variant: 'ghost',
          }
        )}
      />
    );
  }

  if (site.runtime === 'asp') {
    return (
      <EmptyState
        size="page"
        data-testid="terminal-unsupported-notice"
        picture={<TerminalWireframe accent={false} locked />}
        title={t('empty.locked_unsupported', { tool: t('nav.terminal') })}
        description={t('empty.locked_unsupported_desc', { plugin: 'cmd.exec' })}
        actions={
          onBackToDiagnostics
            ? [
                {
                  label: t('empty.back_to_diagnostics'),
                  onClick: onBackToDiagnostics,
                  variant: 'ghost',
                },
              ]
            : undefined
        }
      />
    );
  }

  // Prevent WKWebView mousedown blur from interfering while the prompt input is focused.
  function preservePromptFocusOnMouseDown(e: React.MouseEvent<HTMLButtonElement>) {
    if (e.button === 0) {
      e.preventDefault();
    }
  }

  function handleButtonMouseUp(e: React.MouseEvent<HTMLButtonElement>, action: () => void) {
    if (e.button !== 0 || e.currentTarget.disabled || windowMouseDownRef.current) return;
    lastOrphanUpAtRef.current = performance.now();
    action();
  }

  function handleButtonClick(action: () => void) {
    if (performance.now() - lastOrphanUpAtRef.current < ORPHAN_UP_DEDUPE_MS) return;
    action();
  }

  function focusPromptAtEnd(nextText?: string) {
    if (nextText !== undefined) {
      setCmdInput(nextText);
      setHistoryIdx(-1);
    }
    requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.focus({ preventScroll: true });
      const len = el.value.length;
      el.setSelectionRange(len, len);
    });
  }

  function handleClearScreen() {
    if (entries.length === 0) return;
    setOutputFilter('');
    measureScreenHeight();
    setClearAnchorIndex(entries.length);
    setClearNonce((n) => n + 1);
  }

  function handleCommitCwdEdit() {
    const trimmed = cwdDraft.trim();
    setEditingCwd(false);
    if (!trimmed) {
      setCwd(defaultCwd);
      onUpdatePreferencesRef.current?.({ cwd: '' });
      return;
    }
    if (trimmed !== cwd) {
      setCwd(trimmed);
      onUpdatePreferencesRef.current?.({ cwd: trimmed });
      pushToast(t('term.toast_updated_cwd', { cwd: trimmed }), 'success');
    }
  }

  function commitShellPath(next: string) {
    setShellPath(next);
    const validation = validateShellPathInput(next);
    setShellPathError(validation);
    if (validation !== 'ok') return;
    const trimmed = next.trim();
    if (trimmed === (preferencesRef.current?.shell_path ?? '')) return;
    onUpdatePreferencesRef.current?.({ shell_path: trimmed });
  }

  function commitCommandTemplate(next: string) {
    setCommandTemplate(next);
    const validation = validateCommandTemplateInput(next);
    setTemplateError(validation);
    if (validation !== 'ok') return;
    const trimmed = next.trim();
    if (trimmed === (preferencesRef.current?.command_template ?? '')) return;
    onUpdatePreferencesRef.current?.({ command_template: trimmed });
  }

  function shellPathErrorText(validation: ShellPathValidation): string {
    if (validation === 'not_absolute') return t('term.shell_path_requires_absolute');
    if (validation === 'control_character') return t('term.shell_path_invalid_character');
    if (validation === 'too_long') return t('term.shell_path_too_long');
    return '';
  }

  function templateErrorText(validation: CommandTemplateValidation): string {
    if (validation === 'missing_placeholder')
      return t('term.command_template_requires_placeholder');
    if (validation === 'too_long') return t('term.command_template_too_long');
    return '';
  }

  async function disableOpsec(resumePending: boolean): Promise<boolean> {
    if (opsecDisabling) return false;
    const pending = resumePending ? blockedCommand : null;
    setOpsecDisabling(true);
    try {
      const status = await api.setOpsecEnabled(false);
      setOpsecEnabled(status.enabled);
      notifyOpsecStatusChanged(status.enabled);
      pushToast(t('opsec.disabled_toast'), 'success');
      if (pending) {
        setBlockedCommand(null);
        void runCommand(pending.cmd, pending.identity);
      } else {
        setBlockedCommand(null);
      }
      return !status.enabled;
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4500);
      return false;
    } finally {
      setOpsecDisabling(false);
    }
  }

  function handleCodeOperationCompleted(completion: CodeOperationCompletion) {
    const id = entryIdRef.current++;
    setEntries((prev) => [
      ...prev,
      {
        id,
        cmd: completion.cmd,
        cwdBefore: cwd,
        cwdAfter: cwd || undefined,
        timestamp: new Date().toLocaleTimeString(),
        response: {
          exit_code: 0,
          stdout: completion.stdout,
          stderr: '',
          cwd,
          backend: completion.backend,
          duration_ms: completion.durationMs,
          truncated: false,
        },
      },
    ]);
    setLiveAnnouncement(t('term.announce_exit', { code: 0 }));
  }

  async function runCommand(rawCmd?: string, identityOverride?: CommandIdentity) {
    if (offlineCachedMode) return;
    const cmd = (rawCmd !== undefined ? rawCmd : cmdInput).trim();
    if (!cmd || runningRef.current) return;
    const requestIdentity = identityOverride ?? identity;

    if (cmd === 'clear' || cmd === 'cls') {
      setCmdInput('');
      draftBeforeHistoryRef.current = '';
      handleClearScreen();
      return;
    }

    const isStandaloneCd =
      cmd === 'cd' ||
      (cmd.startsWith('cd ') &&
        !cmd.includes('&&') &&
        !cmd.includes('||') &&
        !cmd.includes(';') &&
        !cmd.includes('|') &&
        !cmd.includes('\n'));
    if (!isStandaloneCd) {
      const nextShellErr = validateShellPathInput(shellPath);
      const nextTplErr = validateCommandTemplateInput(commandTemplate);
      if (nextShellErr !== 'ok' || nextTplErr !== 'ok') {
        setShellPathError(nextShellErr);
        setTemplateError(nextTplErr);
        setOptionsOpen(true);
        const msg =
          nextShellErr !== 'ok' ? shellPathErrorText(nextShellErr) : templateErrorText(nextTplErr);
        if (msg) pushToast(msg, 'error', 4500);
        return;
      }
    }

    const cwdBefore = cwd;
    setCmdInput('');
    draftBeforeHistoryRef.current = '';
    setHistory((prev) => (prev[prev.length - 1] === cmd ? prev : [...prev.slice(-99), cmd]));
    setHistoryIdx(-1);
    setBlockedCommand(null);
    runningRef.current = true;
    setRunning(true);

    const id = entryIdRef.current++;
    const ts = new Date().toLocaleTimeString();
    const ctrl = new AbortController();
    execAbortRef.current = ctrl;
    setActiveExecution({
      id,
      cmd,
      cwdBefore,
      promptUser: promptUserForIdentity(requestIdentity),
      startedAt: Date.now(),
      timeoutMs,
      shell,
    });

    try {
      const resp = await api.cmdExec(
        site.id,
        {
          cmd,
          cwd: cwdBefore || undefined,
          shell,
          ...(shellPath.trim() ? { shell_path: shellPath.trim() } : {}),
          ...(commandTemplate.trim() ? { command_template: commandTemplate.trim() } : {}),
          encoding,
          backend,
          identity: requestIdentity,
          timeout_ms: timeoutMs,
        },
        ctrl.signal
      );
      if (resp.cwd) {
        setCwd(resp.cwd);
        onUpdatePreferencesRef.current?.({ cwd: resp.cwd });
      }
      setEntries((prev) => [
        ...prev,
        {
          id,
          cmd,
          cwdBefore: cwdBefore || resp.cwd || '',
          cwdAfter: resp.cwd || undefined,
          timestamp: ts,
          response: resp,
          privilege: resp.privilege,
        },
      ]);
      setLiveAnnouncement(
        resp.timed_out
          ? t('term.announce_timeout')
          : t('term.announce_exit', { code: resp.exit_code })
      );
    } catch (err) {
      const wasAborted = ctrl.signal.aborted;
      const errorCode = err instanceof ApiError ? err.code : undefined;
      if (errorCode === 'opsec_blocked') {
        setBlockedCommand({ cmd, identity: requestIdentity });
      }
      setEntries((prev) => [
        ...prev,
        {
          id,
          cmd,
          cwdBefore,
          timestamp: ts,
          aborted: wasAborted,
          error: wasAborted
            ? t('term.aborted_notice')
            : errorCode === 'opsec_blocked'
              ? t('term.opsec_blocked_error')
              : formatErrorHint(err),
          errorCode,
          privilege: {
            requested_identity: requestIdentity,
            effective_identity: '',
            elevated: false,
            executor_kind: '',
          },
        },
      ]);
      if (isPrivilegeRecoveryCode(errorCode)) {
        void privilegeController.refresh();
      }
      setLiveAnnouncement(wasAborted ? t('term.announce_aborted') : t('term.announce_error'));
    } finally {
      if (execAbortRef.current === ctrl) execAbortRef.current = null;
      runningRef.current = false;
      setRunning(false);
      setActiveExecution(null);
    }
  }

  async function handleElevateAndRetry(entry: TerminalTranscriptEntry) {
    if (runningRef.current || privilegeController.busy !== 'idle') return;
    setPrivilegeRetryEntryId(entry.id);
    try {
      const result = await privilegeController.elevate({
        allow_file_drop: privilegeController.preferences.allow_file_drop,
        chains: privilegeController.preferences.selected_chains,
      });
      if (!result || result.error_code || result.status !== 'elevated') {
        pushToast(t('term.privilege_elevation_failed'), 'error');
        return;
      }
      await runCommand(entry.cmd, 'elevated');
    } finally {
      setPrivilegeRetryEntryId(null);
    }
  }

  function renderRecoveryActions(entry: TerminalTranscriptEntry) {
    if (!isPrivilegeRecoveryCode(entry.errorCode)) {
      return (
        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={running}
            onClick={() => focusPromptAtEnd(entry.cmd)}
          >
            {t('term.edit_command')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="secondary"
            disabled={running}
            onClick={() => void runCommand(entry.cmd)}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('term.retry_command')}
          </Button>
        </div>
      );
    }
    const retryBusy = privilegeRetryEntryId === entry.id || privilegeController.busy !== 'idle';
    return (
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Button
          type="button"
          size="xs"
          disabled={running || retryBusy}
          data-testid="terminal-privilege-elevate-retry"
          onClick={() => void handleElevateAndRetry(entry)}
        >
          {retryBusy ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('term.privilege_retry_elevate')}
        </Button>
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={running}
          data-testid="terminal-privilege-retry-original"
          onClick={() => {
            void privilegeController.savePreferences({ command_identity: 'original' });
            void runCommand(entry.cmd, 'original');
          }}
        >
          {t('term.privilege_retry_original')}
        </Button>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          disabled={running}
          onClick={() => focusPromptAtEnd(entry.cmd)}
        >
          {t('term.edit_command')}
        </Button>
      </div>
    );
  }

  function handleKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (e.nativeEvent.isComposing) return;
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      void runCommand();
      return;
    }
    if (e.key === 'ArrowUp') {
      if (!isCursorOnFirstLine(cmdInput, e.currentTarget.selectionStart)) return;
      const stepped = stepHistoryUp(history, historyIdx, cmdInput, draftBeforeHistoryRef.current);
      if (!stepped) return;
      e.preventDefault();
      draftBeforeHistoryRef.current = stepped.nextDraft;
      setHistoryIdx(stepped.nextIdx);
      setCmdInput(stepped.nextInput);
    } else if (e.key === 'ArrowDown') {
      if (!isCursorOnLastLine(cmdInput, e.currentTarget.selectionEnd)) return;
      const stepped = stepHistoryDown(history, historyIdx, draftBeforeHistoryRef.current);
      if (!stepped) return;
      e.preventDefault();
      setHistoryIdx(stepped.nextIdx);
      setCmdInput(stepped.nextInput);
    }
  }

  function handleTerminalKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'l') {
      e.preventDefault();
      handleClearScreen();
      return;
    }
    if (
      (e.ctrlKey || e.metaKey) &&
      !e.altKey &&
      e.key.toLowerCase() === 'f' &&
      entries.length > 0
    ) {
      e.preventDefault();
      filterInputRef.current?.focus();
      filterInputRef.current?.select();
    }
  }

  const MAX_TERMINAL_HIGHLIGHT_MARKS = 600;
  const terminalHighlightCounter = { current: 0 };

  function highlightTerminalText(text: string, query: string): React.ReactNode {
    const trimmed = query.trim();
    if (!trimmed || terminalHighlightCounter.current >= MAX_TERMINAL_HIGHLIGHT_MARKS) return text;
    const lower = text.toLowerCase();
    const q = trimmed.toLowerCase();
    if (!lower.includes(q)) return text;
    const parts: React.ReactNode[] = [];
    let cursor = 0;
    let idx = lower.indexOf(q, cursor);
    let keyIdx = 0;
    while (idx >= 0 && terminalHighlightCounter.current < MAX_TERMINAL_HIGHLIGHT_MARKS) {
      if (idx > cursor) parts.push(text.slice(cursor, idx));
      terminalHighlightCounter.current += 1;
      parts.push(
        <mark
          key={keyIdx++}
          data-scroll-match="true"
          className="rounded-xs bg-status-warn/25 px-0 text-foreground data-[active-match=true]:bg-status-warn/45 data-[active-match=true]:ring-1 data-[active-match=true]:ring-status-warn"
        >
          {text.slice(idx, idx + trimmed.length)}
        </mark>
      );
      cursor = idx + trimmed.length;
      idx = lower.indexOf(q, cursor);
    }
    if (parts.length === 0) return text;
    if (cursor < text.length) parts.push(text.slice(cursor));
    return parts;
  }

  const nonDefaultShell = shell !== 'auto';
  const nonDefaultShellPath = shellPath.trim() !== '';
  const nonDefaultCommandTemplate = commandTemplate.trim() !== '';
  const nonDefaultEncoding = encoding !== 'auto';
  const nonDefaultBackend = terminalMode === 'command' && backend !== 'auto';
  const nonDefaultTimeout = timeoutMs !== 10000;
  const hasOptionOverrides =
    nonDefaultShell ||
    nonDefaultShellPath ||
    nonDefaultCommandTemplate ||
    nonDefaultEncoding ||
    nonDefaultBackend ||
    nonDefaultTimeout;
  const shellSummary = nonDefaultShellPath
    ? shellPath.trim()
    : nonDefaultShell
      ? (SHELL_DISPLAY[shell] ?? shell)
      : t('term.interpreter_auto_short');
  const optionsSummary = `${shellSummary}${nonDefaultBackend ? ` · ${formatBackendLabel(backend)}` : ''}${nonDefaultCommandTemplate ? ` · ${t('term.template_active')}` : ''} · ${nonDefaultEncoding ? formatEncodingLabel(encoding) : t('term.encoding_auto_short')} · ${timeoutMs / 1000}s`;
  const outputWrapClass = wrapLines ? 'whitespace-pre-wrap wrap-anywhere' : 'whitespace-pre';
  const elevatedActive = privilegeController.view?.status === 'elevated';
  const interactiveIdentity =
    privilegeEnabled && privilegeController.view?.status !== 'unsupported';
  const originalPromptUser = username.trim();
  const elevatedIdentityUser = privilegeController.view?.identity?.trim() || '';
  const elevatedPromptUser = elevatedIdentityUser || t('priv.command_elevated');

  function promptUserForIdentity(targetIdentity: CommandIdentity): string {
    if (targetIdentity === 'elevated' && elevatedActive) {
      return elevatedPromptUser;
    }
    return originalPromptUser || (interactiveIdentity ? t('priv.command_original') : '');
  }

  const promptUsername = promptUserForIdentity(identity);
  const promptContext = formatTerminalPromptContext(promptUsername, cwd);
  const cwdLabel = cwd.trim() || '~';

  function renderActiveExecutionBlock() {
    if (!activeExecution) return null;
    const elapsedSec = (elapsedMs / 1000).toFixed(1);
    const timeoutSec = Math.round(activeExecution.timeoutMs / 1000);
    return (
      <div
        data-testid="terminal-entry-running"
        className="flex shrink-0 flex-col gap-2 border-b border-border/60 bg-muted/30 px-3 py-3 last:border-b-0"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 gap-y-1 select-text">
            <span className="inline-flex min-w-0 max-w-full items-baseline gap-2">
              {activeExecution.promptUser && (
                <>
                  <span className="shrink-0 font-semibold">{activeExecution.promptUser}</span>
                  <span className="shrink-0">@</span>
                </>
              )}
              <span className="min-w-0 wrap-anywhere">{activeExecution.cwdBefore || '~'}</span>
            </span>
            <span className="shrink-0 text-muted-foreground">$</span>
            <span className="min-w-0 font-semibold text-foreground wrap-anywhere">
              {activeExecution.cmd}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-2 font-sans text-2xs">
            <Spinner className="size-4 shrink-0 text-muted-foreground" />
            <span className="tabular-nums text-muted-foreground">
              {t('term.running_elapsed', { elapsed: elapsedSec, timeout: timeoutSec })}
            </span>
          </div>
        </div>
      </div>
    );
  }

  function renderEntryBlock(entry: TerminalTranscriptEntry) {
    const resp = entry.response;
    const privilege = entry.privilege ?? resp?.privilege;
    const okExit = Boolean(resp && !resp.timed_out && resp.exit_code === 0);
    const isWarnState = Boolean(entry.aborted || resp?.timed_out);
    const isFailedState = Boolean(
      (!entry.aborted && entry.error) || (resp && !resp.timed_out && resp.exit_code !== 0)
    );
    const showRecoveryActions = !offlineCachedMode && (isWarnState || isFailedState);
    const combinedOutput = [resp?.stdout || '', resp?.stderr || ''].filter(Boolean).join('\n');
    const outputLines = combinedOutput ? combinedOutput.split('\n').length : 0;
    const entryPreview = extractSentencePreview(entry.error || combinedOutput, 40, 140);
    const entryTag = entry.aborted
      ? t('term.aborted_badge')
      : entry.error
        ? t('term.error_badge')
        : resp && !okExit
          ? resp.timed_out
            ? t('term.timeout_badge')
            : t('term.exit_code', { code: resp.exit_code })
          : outputLines > 1
            ? `${outputLines} lines`
            : '';
    const cwdChanged = Boolean(
      entry.cwdAfter && entry.cwdBefore && entry.cwdAfter !== entry.cwdBefore
    );
    const historyUser = resolveHistoryPromptUsername(
      privilege,
      originalPromptUser,
      elevatedIdentityUser
    );
    const friendlyBackend = formatBackendLabel(resp?.backend);
    const iconActionBtnClass =
      'inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-45';

    return (
      <div
        key={entry.id}
        data-terminal-entry-id={entry.id}
        data-terminal-entry-cmd={`$ ${entry.cmd}`}
        data-terminal-entry-preview={entryPreview}
        data-terminal-entry-tag={entryTag}
        data-testid="terminal-entry"
        className={cn(
          'group/entry flex shrink-0 flex-col gap-2 border-b border-border/60 px-3 py-3 last:border-b-0',
          isFailedState && 'bg-destructive/5',
          isWarnState && 'bg-status-warn/5'
        )}
      >
        {/* Entry Header */}
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 gap-y-1 select-text">
            <span
              data-testid="terminal-entry-prompt"
              className="inline-flex min-w-0 max-w-full items-baseline gap-2"
            >
              {historyUser && (
                <>
                  <span className="shrink-0 font-semibold">{historyUser}</span>
                  <span className="shrink-0">@</span>
                </>
              )}
              <span className="min-w-0 wrap-anywhere">
                {entry.cwdBefore || '~'}
                {cwdChanged && (
                  <span className="ml-1 font-normal text-muted-foreground">→ {entry.cwdAfter}</span>
                )}
              </span>
            </span>
            <span className="text-muted-foreground">$</span>
            <span
              data-testid="terminal-entry-command"
              className="min-w-0 font-semibold text-foreground wrap-anywhere"
            >
              {hasFilter ? highlightTerminalText(entry.cmd, outputFilter) : entry.cmd}
            </span>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2 font-sans text-2xs">
            <span className="inline-flex shrink-0" aria-hidden="true">
              {isWarnState ? (
                <HugeiconsIcon
                  icon={Alert02Icon}
                  strokeWidth={2}
                  className="size-4 text-status-warn"
                />
              ) : isFailedState ? (
                <HugeiconsIcon
                  icon={AlertCircleIcon}
                  strokeWidth={2}
                  className="size-4 text-destructive"
                />
              ) : (
                <HugeiconsIcon
                  icon={CheckmarkCircle02Icon}
                  strokeWidth={2}
                  className="size-4 text-status-ok"
                />
              )}
            </span>
            {entry.aborted ? (
              <span className="inline-flex h-5 items-center rounded-sm bg-status-warn/15 px-2 font-mono font-medium text-status-warn">
                {t('term.aborted_badge')}
              </span>
            ) : entry.error ? (
              <span className="inline-flex h-5 items-center rounded-sm bg-destructive/15 px-2 font-mono font-medium text-destructive">
                {t('term.error_badge')}
              </span>
            ) : (
              resp && (
                <>
                  <span
                    className={cn(
                      'inline-flex h-5 items-center rounded-sm px-2 font-mono font-medium',
                      resp.timed_out
                        ? 'bg-status-warn/15 text-status-warn'
                        : okExit
                          ? 'bg-status-ok/15 text-status-ok'
                          : 'bg-destructive/15 text-destructive'
                    )}
                  >
                    {resp.timed_out
                      ? t('term.timeout_badge')
                      : t('term.exit_code', { code: resp.exit_code })}
                  </span>
                  {resp.encoding && (
                    <span
                      data-testid="terminal-entry-encoding"
                      className={cn(
                        'font-mono',
                        resp.encoding !== 'utf-8'
                          ? 'inline-flex h-5 items-center rounded-sm bg-muted px-2 font-medium text-foreground'
                          : isFailedState || isWarnState
                            ? 'text-foreground/75'
                            : 'text-muted-foreground'
                      )}
                    >
                      {formatEncodingLabel(resp.encoding)}
                    </span>
                  )}
                  {friendlyBackend ? (
                    <TooltipLabel
                      content={
                        resp.fallback_reason
                          ? `${t('term.backend_tooltip', { backend: friendlyBackend })} (${resp.fallback_reason})`
                          : t('term.backend_tooltip', { backend: friendlyBackend })
                      }
                    >
                      <span
                        className={cn(
                          'tabular-nums',
                          isFailedState || isWarnState
                            ? 'text-foreground/75'
                            : 'text-muted-foreground'
                        )}
                      >
                        {resp.duration_ms}
                        {'\u00A0'}ms
                      </span>
                    </TooltipLabel>
                  ) : (
                    <span
                      className={cn(
                        'tabular-nums',
                        isFailedState || isWarnState
                          ? 'text-foreground/75'
                          : 'text-muted-foreground'
                      )}
                    >
                      {resp.duration_ms}
                      {'\u00A0'}ms
                    </span>
                  )}
                </>
              )
            )}

            <span
              className={cn(
                'tabular-nums',
                isFailedState || isWarnState ? 'text-foreground/75' : 'text-muted-foreground'
              )}
            >
              {entry.timestamp}
            </span>

            <div className="flex items-center gap-1">
              {combinedOutput && (
                <TooltipLabel content={t('term.copy_output')}>
                  <button
                    type="button"
                    aria-label={t('term.copy_output')}
                    data-local-click-recovery="true"
                    className={iconActionBtnClass}
                    onMouseDown={preservePromptFocusOnMouseDown}
                    onMouseUp={(e) =>
                      handleButtonMouseUp(e, () => {
                        void copyText(combinedOutput).then((ok) => {
                          if (ok) pushToast(t('term.toast_copied_output'), 'success');
                        });
                      })
                    }
                    onClick={() =>
                      handleButtonClick(() => {
                        void copyText(combinedOutput).then((ok) => {
                          if (ok) pushToast(t('term.toast_copied_output'), 'success');
                        });
                      })
                    }
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                  </button>
                </TooltipLabel>
              )}

              <TooltipLabel content={t('term.copy_command')}>
                <button
                  type="button"
                  aria-label={t('term.copy_command')}
                  data-local-click-recovery="true"
                  className={iconActionBtnClass}
                  onMouseDown={preservePromptFocusOnMouseDown}
                  onMouseUp={(e) =>
                    handleButtonMouseUp(e, () => {
                      void copyText(entry.cmd).then((ok) => {
                        if (ok) pushToast(t('term.toast_copied_command'), 'success');
                      });
                    })
                  }
                  onClick={() =>
                    handleButtonClick(() => {
                      void copyText(entry.cmd).then((ok) => {
                        if (ok) pushToast(t('term.toast_copied_command'), 'success');
                      });
                    })
                  }
                >
                  <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} className="size-4" />
                </button>
              </TooltipLabel>

              {!offlineCachedMode && (
                <>
                  <TooltipLabel content={t('term.edit_command')}>
                    <button
                      type="button"
                      aria-label={t('term.edit_command')}
                      data-local-click-recovery="true"
                      className={iconActionBtnClass}
                      onMouseDown={preservePromptFocusOnMouseDown}
                      onMouseUp={(e) => handleButtonMouseUp(e, () => focusPromptAtEnd(entry.cmd))}
                      onClick={() => handleButtonClick(() => focusPromptAtEnd(entry.cmd))}
                    >
                      <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} className="size-4" />
                    </button>
                  </TooltipLabel>

                  <TooltipLabel content={t('term.rerun_command')}>
                    <button
                      type="button"
                      aria-label={t('term.rerun_command')}
                      disabled={running}
                      data-local-click-recovery="true"
                      className={iconActionBtnClass}
                      onMouseDown={preservePromptFocusOnMouseDown}
                      onMouseUp={(e) =>
                        handleButtonMouseUp(e, () => {
                          void runCommand(entry.cmd);
                        })
                      }
                      onClick={() =>
                        handleButtonClick(() => {
                          void runCommand(entry.cmd);
                        })
                      }
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                    </button>
                  </TooltipLabel>
                </>
              )}
            </div>
          </div>
        </div>

        {/* Entry Body */}
        {entry.error ? (
          <div className="flex flex-wrap items-center justify-between gap-2 font-sans text-xs">
            <span
              className={cn(
                'min-w-0 flex-1 break-words select-text',
                entry.aborted ? 'text-status-warn' : 'text-destructive'
              )}
            >
              {entry.error}
            </span>
            {showRecoveryActions && renderRecoveryActions(entry)}
          </div>
        ) : (
          <div className="flex flex-col gap-2">
            {resp?.stdout && (
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-80"
                viewportClassName={cn(
                  'noone-log-text pr-4 pb-4 leading-relaxed text-foreground',
                  outputWrapClass
                )}
                viewportProps={{ 'data-terminal-match-tag': 'stdout' }}
                padContent={false}
              >
                {hasFilter ? highlightTerminalText(resp.stdout, outputFilter) : resp.stdout}
              </ScrollArea>
            )}
            {resp?.stderr && (
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-60 rounded-sm bg-destructive/8"
                viewportClassName={cn(
                  'noone-log-text p-2 pr-4 pb-4 leading-relaxed text-destructive',
                  outputWrapClass
                )}
                viewportProps={{ 'data-terminal-match-tag': 'stderr' }}
                padContent={false}
              >
                {hasFilter ? highlightTerminalText(resp.stderr, outputFilter) : resp.stderr}
              </ScrollArea>
            )}
            {resp && !resp.stdout && !resp.stderr && (
              <div className="font-sans text-2xs italic text-muted-foreground">
                {t('term.no_output')}
              </div>
            )}
            {resp?.truncated && (
              <div className="flex items-start gap-2 rounded-sm bg-status-warn/10 px-2 py-1 font-sans text-xs text-status-warn">
                <HugeiconsIcon
                  icon={Alert02Icon}
                  strokeWidth={2}
                  className="size-4 shrink-0 translate-y-0.5"
                />
                <span>{t('term.truncated')}</span>
              </div>
            )}
            {showRecoveryActions && (
              <div className="pt-1 font-sans">{renderRecoveryActions(entry)}</div>
            )}
          </div>
        )}
      </div>
    );
  }

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3"
      data-testid="terminal-view"
      onKeyDown={handleTerminalKeyDown}
    >
      {/* Screen-reader completion announcer */}
      <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {liveAnnouncement}
      </div>

      {opsecEnabled && !offlineCachedMode && (
        <div
          role="alert"
          data-testid="terminal-opsec-warning"
          className="flex shrink-0 flex-wrap items-start gap-2 rounded-md border border-status-warn/60 bg-status-warn/10 px-3 py-2 text-xs text-foreground"
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            className="mt-0 size-4 shrink-0 text-status-warn"
          />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="font-semibold">{t('opsec.terminal_banner_title')}</span>
            <span className="text-muted-foreground">{t('opsec.terminal_banner_desc')}</span>
          </div>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="terminal-opsec-disable-btn"
            disabled={opsecDisabling}
            onClick={() => void disableOpsec(false)}
          >
            {opsecDisabling && <Spinner data-icon="inline-start" />}
            {t('opsec.disable_button')}
          </Button>
        </div>
      )}

      {opsecEnabled && blockedCommand && !offlineCachedMode && (
        <div
          role="alert"
          data-testid="terminal-opsec-blocked"
          className="flex shrink-0 flex-wrap items-start gap-2 rounded-md border border-status-warn/60 bg-card px-3 py-2 text-xs text-foreground shadow-sm"
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            className="mt-0 size-4 shrink-0 text-status-warn"
          />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="font-semibold">{t('opsec.blocked_title')}</span>
            <span className="text-muted-foreground">{t('opsec.blocked_desc')}</span>
            <ScrollArea
              variant="compact"
              className="max-h-16 rounded-sm bg-muted/50"
              viewportClassName="px-2 py-1"
            >
              <code className="block font-mono text-2xs break-all whitespace-pre-wrap text-foreground select-text">
                {blockedCommand.cmd}
              </code>
            </ScrollArea>
          </div>
          <Button
            type="button"
            size="xs"
            variant="default"
            data-testid="terminal-opsec-blocked-disable-btn"
            disabled={opsecDisabling}
            onClick={() => void disableOpsec(true)}
          >
            {opsecDisabling && <Spinner data-icon="inline-start" />}
            {t('opsec.disable_and_run_button')}
          </Button>
        </div>
      )}

      {/* Distilled Top Control Strip */}
      <div
        className="flex shrink-0 flex-wrap items-center justify-between gap-2"
        data-testid="terminal-top-controls"
      >
        {/* Group 1: Mode Switch + Quick Presets (safe fill-on-click, Shift/Cmd+Click to run) */}
        {!offlineCachedMode && (
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <SegmentedControl
              size="sm"
              value={terminalMode}
              onValueChange={(v) => setTerminalMode(v === 'pty' ? 'pty' : 'command')}
              data-testid="terminal-mode-switch"
            >
              <SegmentedControlItem value="command" data-testid="terminal-mode-command">
                {t('term.mode_command')}
              </SegmentedControlItem>
              <SegmentedControlItem value="pty" data-testid="terminal-mode-pty">
                {t('term.mode_pty')}
              </SegmentedControlItem>
            </SegmentedControl>
            {terminalMode === 'command' && (
              <>
                <span className="text-2xs text-muted-foreground">{t('term.presets')}:</span>
                {presets.map((p) => (
                  <TooltipLabel
                    key={p.cmd}
                    content={t('term.preset_tooltip', { cmd: p.cmd })}
                    side="bottom"
                  >
                    <button
                      type="button"
                      disabled={running}
                      data-local-click-recovery="true"
                      onMouseDown={preservePromptFocusOnMouseDown}
                      onMouseUp={(e) =>
                        handleButtonMouseUp(e, () => {
                          if (e.shiftKey || e.metaKey || e.ctrlKey) {
                            void runCommand(p.cmd);
                          } else {
                            focusPromptAtEnd(p.cmd);
                          }
                        })
                      }
                      onClick={(e) =>
                        handleButtonClick(() => {
                          if (e.shiftKey || e.metaKey || e.ctrlKey) {
                            void runCommand(p.cmd);
                          } else {
                            focusPromptAtEnd(p.cmd);
                          }
                        })
                      }
                      className="cursor-pointer select-none rounded-sm border border-border/70 bg-muted/30 px-2 py-1 font-mono text-2xs text-foreground/85 transition-colors hover:border-primary/50 hover:bg-muted/60 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:opacity-50"
                    >
                      {p.label}
                    </button>
                  </TooltipLabel>
                ))}
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="terminal-code-ops-trigger"
                      />
                    }
                  >
                    <HugeiconsIcon
                      icon={FolderArchiveIcon}
                      strokeWidth={2}
                      data-icon="inline-start"
                    />
                    {t('term.code_ops')}
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start" className="w-80">
                    <div className="px-2 py-1 text-2xs leading-relaxed text-muted-foreground">
                      {t('term.code_ops_hint')}
                    </div>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      data-testid="terminal-code-op-zip-compress"
                      onClick={() => setCodeOperation('zip-compress')}
                    >
                      <HugeiconsIcon icon={FolderArchiveIcon} strokeWidth={2} />
                      {t('term.code_op_zip_compress')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      data-testid="terminal-code-op-zip-extract"
                      onClick={() => setCodeOperation('zip-extract')}
                    >
                      <HugeiconsIcon icon={FolderArchiveIcon} strokeWidth={2} />
                      {t('term.code_op_zip_extract')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </>
            )}
          </div>
        )}

        {/* Group 2–4: Filter + Session Options Popover + Utility Actions */}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {entries.length > 0 && (
            <InputGroup size="sm" className={cn('bg-background', hasFilter ? 'w-64' : 'w-44')}>
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-4" />
              </InputGroupAddon>
              <InputGroupInput
                ref={filterInputRef}
                aria-label={t('term.filter_aria')}
                data-testid="terminal-filter-input"
                value={outputFilter}
                onChange={(e) => setOutputFilter(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') {
                    e.preventDefault();
                    setOutputFilter('');
                    inputRef.current?.focus({ preventScroll: true });
                  } else if (e.key === 'Enter' && hasFilter) {
                    e.preventDefault();
                    jumpToSearchMatch(e.shiftKey ? -1 : 1);
                  }
                }}
                placeholder={t('term.filter_placeholder')}
              />
              {hasFilter && (
                <InputGroupAddon align="inline-end" className="gap-1 pr-1">
                  <span
                    data-testid="terminal-filter-count"
                    className="px-1 font-mono text-2xs tabular-nums text-muted-foreground"
                  >
                    {t('term.filter_match_count', {
                      current: searchMatches.length > 0 ? activeMatchIdx + 1 : 0,
                      total: searchMatches.length,
                    })}
                  </span>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('term.filter_prev_match')}
                    data-testid="terminal-filter-prev"
                    disabled={searchMatches.length === 0}
                    onClick={() => jumpToSearchMatch(-1)}
                  >
                    <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={2} className="size-4" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('term.filter_next_match')}
                    data-testid="terminal-filter-next"
                    disabled={searchMatches.length === 0}
                    onClick={() => jumpToSearchMatch(1)}
                  >
                    <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} className="size-4" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('term.filter_clear')}
                    data-testid="terminal-filter-clear"
                    onClick={() => {
                      setOutputFilter('');
                      filterInputRef.current?.focus();
                    }}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
                  </InputGroupButton>
                </InputGroupAddon>
              )}
            </InputGroup>
          )}

          {!offlineCachedMode && (
            <Popover open={optionsOpen} onOpenChange={setOptionsOpen}>
              <PopoverTrigger
                render={
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="terminal-options-trigger"
                    className={cn(
                      'font-mono text-2xs',
                      shellPathError !== 'ok' || templateError !== 'ok'
                        ? 'border-destructive/60 bg-destructive/10 text-destructive'
                        : hasOptionOverrides && 'border-primary/50 bg-primary/8 text-primary'
                    )}
                  />
                }
              >
                <HugeiconsIcon
                  icon={SlidersHorizontalIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
                <span>{optionsSummary}</span>
              </PopoverTrigger>
              <PopoverContent align="end" className="flex w-[min(92vw,26rem)] flex-col gap-3 p-4">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-foreground">
                    {t('term.options_title')}
                  </span>
                  {hasOptionOverrides && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => {
                        setShell('auto');
                        setShellPath('');
                        setCommandTemplate('');
                        setShellPathError('ok');
                        setTemplateError('ok');
                        setEncoding('auto');
                        setTimeoutMs(10000);
                        onUpdatePreferencesRef.current?.({
                          shell: 'auto',
                          shell_path: '',
                          command_template: '',
                          encoding: 'auto',
                          timeout_ms: 10000,
                        });
                      }}
                    >
                      {t('common.reset')}
                    </Button>
                  )}
                </div>

                <div className="flex flex-col gap-1">
                  <label
                    htmlFor="terminal-interpreter-select"
                    className="text-2xs font-medium text-muted-foreground"
                  >
                    {t('term.interpreter')}
                  </label>
                  <NativeSelect
                    id="terminal-interpreter-select"
                    size="sm"
                    className="w-full"
                    aria-label={t('term.interpreter')}
                    data-testid="terminal-interpreter-select"
                    value={shell}
                    disabled={offlineCachedMode}
                    onChange={(e) => {
                      const nextShell = e.target.value as TerminalShell;
                      setShell(nextShell);
                      onUpdatePreferencesRef.current?.({ shell: nextShell });
                    }}
                  >
                    <NativeSelectOption value="auto">
                      {t('term.interpreter_auto_short')}
                    </NativeSelectOption>
                    {isWindowsTarget ? (
                      <>
                        <NativeSelectOptGroup label={t('term.interpreter_group_recommended')}>
                          <NativeSelectOption value="cmd">cmd.exe</NativeSelectOption>
                          <NativeSelectOption value="powershell">PowerShell</NativeSelectOption>
                        </NativeSelectOptGroup>
                        <NativeSelectOptGroup label={t('term.interpreter_group_other')}>
                          <NativeSelectOption value="sh">/bin/sh</NativeSelectOption>
                          <NativeSelectOption value="bash">/bin/bash</NativeSelectOption>
                        </NativeSelectOptGroup>
                      </>
                    ) : (
                      <>
                        <NativeSelectOptGroup label={t('term.interpreter_group_recommended')}>
                          <NativeSelectOption value="sh">/bin/sh</NativeSelectOption>
                          <NativeSelectOption value="bash">/bin/bash</NativeSelectOption>
                        </NativeSelectOptGroup>
                        <NativeSelectOptGroup label={t('term.interpreter_group_other')}>
                          <NativeSelectOption value="cmd">cmd.exe</NativeSelectOption>
                          <NativeSelectOption value="powershell">PowerShell</NativeSelectOption>
                        </NativeSelectOptGroup>
                      </>
                    )}
                  </NativeSelect>
                </div>

                <div className="flex flex-col gap-1">
                  <label
                    htmlFor="terminal-shell-path-input"
                    className="text-2xs font-medium text-muted-foreground"
                  >
                    {t('term.shell_path')}
                  </label>
                  <Input
                    id="terminal-shell-path-input"
                    size="sm"
                    className="font-mono text-2xs"
                    data-testid="terminal-shell-path-input"
                    aria-label={t('term.shell_path')}
                    aria-invalid={shellPathError !== 'ok'}
                    value={shellPath}
                    disabled={offlineCachedMode}
                    placeholder={t('term.shell_path_placeholder')}
                    onChange={(e) => {
                      setShellPath(e.target.value);
                      setShellPathError(validateShellPathInput(e.target.value));
                    }}
                    onBlur={(e) => commitShellPath(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') e.currentTarget.blur();
                    }}
                  />
                  <span
                    role={shellPathError !== 'ok' ? 'alert' : undefined}
                    data-testid={
                      shellPathError !== 'ok'
                        ? 'terminal-shell-path-error'
                        : 'terminal-shell-path-hint'
                    }
                    className={cn(
                      'text-3xs leading-relaxed',
                      shellPathError !== 'ok' ? 'text-destructive' : 'text-muted-foreground'
                    )}
                  >
                    {shellPathError !== 'ok'
                      ? shellPathErrorText(shellPathError)
                      : t('term.shell_path_hint')}
                  </span>
                </div>

                <div className="flex flex-col gap-1">
                  <label
                    htmlFor="terminal-command-template-input"
                    className="text-2xs font-medium text-muted-foreground"
                  >
                    {t('term.command_template')}
                  </label>
                  <Textarea
                    id="terminal-command-template-input"
                    className="min-h-[3.25rem] font-mono text-2xs"
                    data-testid="terminal-command-template-input"
                    aria-label={t('term.command_template')}
                    aria-invalid={templateError !== 'ok'}
                    value={commandTemplate}
                    disabled={offlineCachedMode}
                    placeholder={t('term.command_template_placeholder')}
                    onChange={(e) => {
                      setCommandTemplate(e.target.value);
                      setTemplateError(validateCommandTemplateInput(e.target.value));
                    }}
                    onBlur={(e) => commitCommandTemplate(e.target.value)}
                  />
                  <span
                    role={templateError !== 'ok' ? 'alert' : undefined}
                    data-testid={
                      templateError !== 'ok'
                        ? 'terminal-command-template-error'
                        : 'terminal-command-template-hint'
                    }
                    className={cn(
                      'text-3xs leading-relaxed',
                      templateError !== 'ok' ? 'text-destructive' : 'text-muted-foreground'
                    )}
                  >
                    {templateError !== 'ok'
                      ? templateErrorText(templateError)
                      : t('term.command_template_hint')}
                  </span>
                </div>

                <div className="flex flex-col gap-1">
                  <label
                    htmlFor="terminal-encoding-select"
                    className="text-2xs font-medium text-muted-foreground"
                  >
                    {t('term.encoding')}
                  </label>
                  <NativeSelect
                    id="terminal-encoding-select"
                    size="sm"
                    className="w-full"
                    aria-label={t('term.encoding')}
                    data-testid="terminal-encoding-select"
                    value={encoding}
                    disabled={offlineCachedMode}
                    onChange={(e) => {
                      const nextEncoding = e.target.value as TerminalEncoding;
                      setEncoding(nextEncoding);
                      onUpdatePreferencesRef.current?.({ encoding: nextEncoding });
                    }}
                  >
                    <NativeSelectOptGroup label={t('term.encoding_group_common')}>
                      <NativeSelectOption value="auto">
                        {t('term.encoding_auto_short')}
                      </NativeSelectOption>
                      <NativeSelectOption value="utf-8">UTF-8</NativeSelectOption>
                      <NativeSelectOption value="utf-16le">UTF-16LE</NativeSelectOption>
                    </NativeSelectOptGroup>
                    <NativeSelectOptGroup label={t('term.encoding_group_cjk')}>
                      <NativeSelectOption value="gbk">GBK</NativeSelectOption>
                      <NativeSelectOption value="gb18030">GB18030</NativeSelectOption>
                      <NativeSelectOption value="big5">Big5</NativeSelectOption>
                      <NativeSelectOption value="shift_jis">Shift_JIS</NativeSelectOption>
                      <NativeSelectOption value="euc-kr">EUC-KR</NativeSelectOption>
                    </NativeSelectOptGroup>
                    <NativeSelectOptGroup label={t('term.encoding_group_other')}>
                      <NativeSelectOption value="windows-1252">Windows-1252</NativeSelectOption>
                    </NativeSelectOptGroup>
                  </NativeSelect>
                </div>

                {terminalMode === 'command' ? (
                  <div className="flex flex-col gap-1">
                    <label
                      htmlFor="terminal-backend-select"
                      className="text-2xs font-medium text-muted-foreground"
                    >
                      {t('term.backend_label')}
                    </label>
                    <NativeSelect
                      id="terminal-backend-select"
                      size="sm"
                      className="w-full font-mono"
                      aria-label={t('term.backend_label')}
                      data-testid="terminal-backend-select"
                      value={backend}
                      disabled={offlineCachedMode}
                      onChange={(e) => {
                        const nextBackend = e.target.value as CmdExecBackend;
                        setBackend(nextBackend);
                        onUpdatePreferencesRef.current?.({ backend: nextBackend });
                      }}
                    >
                      <NativeSelectOption value="auto">{t('term.backend_auto')}</NativeSelectOption>
                      <NativeSelectOption value="process_builder">
                        {t('term.backend_process_builder')}
                      </NativeSelectOption>
                      <NativeSelectOption value="fork_and_exec">
                        {t('term.backend_fork_and_exec')}
                      </NativeSelectOption>
                      <NativeSelectOption value="jna">{t('term.backend_jna')}</NativeSelectOption>
                      <NativeSelectOption value="ffm">{t('term.backend_ffm')}</NativeSelectOption>
                      <NativeSelectOption value="native_helper">
                        {t('term.backend_native_helper')}
                      </NativeSelectOption>
                    </NativeSelect>
                  </div>
                ) : (
                  <p
                    className="text-2xs leading-relaxed text-muted-foreground"
                    data-testid="terminal-pty-backend-note"
                  >
                    {t('term.pty_backend_note')}
                  </p>
                )}

                <div className="flex flex-col gap-1">
                  <span
                    id="terminal-timeout-label"
                    className="text-2xs font-medium text-muted-foreground"
                  >
                    {t('term.timeout')}
                  </span>
                  <SegmentedControl
                    size="sm"
                    className="w-full justify-between"
                    aria-labelledby="terminal-timeout-label"
                    data-testid="terminal-timeout-select"
                    disabled={offlineCachedMode}
                    value={String(timeoutMs)}
                    onValueChange={(v) => {
                      const nextTimeout = Number(v);
                      setTimeoutMs(nextTimeout);
                      onUpdatePreferencesRef.current?.({ timeout_ms: nextTimeout });
                    }}
                  >
                    <SegmentedControlItem
                      value="5000"
                      className="flex-1"
                      data-testid="terminal-timeout-5000"
                    >
                      5s
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="10000"
                      className="flex-1"
                      data-testid="terminal-timeout-10000"
                    >
                      10s
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="25000"
                      className="flex-1"
                      data-testid="terminal-timeout-25000"
                    >
                      25s
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="60000"
                      className="flex-1"
                      data-testid="terminal-timeout-60000"
                    >
                      60s
                    </SegmentedControlItem>
                  </SegmentedControl>
                </div>
              </PopoverContent>
            </Popover>
          )}

          <TooltipLabel
            content={wrapLines ? t('term.wrap_lines_on') : t('term.wrap_lines_off')}
            side="bottom"
          >
            <Button
              type="button"
              size="icon-sm"
              variant={wrapLines ? 'secondary' : 'ghost'}
              aria-label={t('term.wrap_lines')}
              aria-pressed={wrapLines}
              data-testid="terminal-wrap-toggle"
              onClick={() => {
                setWrapLines((prev) => {
                  const next = !prev;
                  onUpdatePreferencesRef.current?.({ wrap_lines: next });
                  return next;
                });
              }}
            >
              <HugeiconsIcon icon={TextWrapIcon} strokeWidth={2} className="size-4" />
            </Button>
          </TooltipLabel>

          {!offlineCachedMode && (
            <TooltipLabel content={`${t('term.clear')} (Ctrl+L)`} side="bottom">
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={t('term.clear')}
                data-testid="terminal-clear-screen-btn"
                data-local-click-recovery="true"
                disabled={entries.length === 0}
                onMouseDown={preservePromptFocusOnMouseDown}
                onMouseUp={(e) => handleButtonMouseUp(e, handleClearScreen)}
                onClick={() => handleButtonClick(handleClearScreen)}
              >
                <HugeiconsIcon icon={EraserIcon} strokeWidth={2} className="size-4" />
              </Button>
            </TooltipLabel>
          )}

          <Popover open={helpOpen} onOpenChange={setHelpOpen}>
            <TooltipLabel content={t('term.help_title')} side="bottom">
              <PopoverTrigger
                render={
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t('term.help_title')}
                    data-testid="terminal-help-trigger"
                  />
                }
              >
                <HugeiconsIcon icon={HelpCircleIcon} strokeWidth={2} className="size-4" />
              </PopoverTrigger>
            </TooltipLabel>
            <PopoverContent align="end" className="flex w-80 flex-col gap-3 p-4 text-xs">
              <div className="font-semibold text-foreground">{t('term.help_title')}</div>
              <p className="leading-relaxed text-muted-foreground">{t('term.help_stateless')}</p>
              <p className="leading-relaxed text-muted-foreground">{t('term.help_encoding')}</p>
              <dl className="grid grid-cols-[auto_1fr] items-center gap-x-3 gap-y-2 border-t border-border pt-3 text-2xs">
                {SHORTCUT_LEGEND.map((item) => (
                  <React.Fragment key={item.labelKey}>
                    <dt className="font-mono text-foreground">{item.keys}</dt>
                    <dd className="text-muted-foreground">{t(item.labelKey)}</dd>
                  </React.Fragment>
                ))}
              </dl>
            </PopoverContent>
          </Popover>

          {offlineCachedMode ? (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={entries.length === 0}
              onClick={() => void handleExportTranscript()}
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('term.export_log')}
            </Button>
          ) : (
            <TooltipLabel content={t('term.export_log')} side="bottom">
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={t('term.export_log')}
                data-testid="terminal-export-btn"
                disabled={entries.length === 0}
                onClick={() => void handleExportTranscript()}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} className="size-4" />
              </Button>
            </TooltipLabel>
          )}
        </div>
      </div>

      {terminalMode === 'pty' ? (
        <div className="flex min-h-0 flex-1 flex-col gap-2">
          {privilegeEnabled && <PrivilegeBar controller={privilegeController} embedded />}
          <PtyTerminalPane
            siteId={site.id}
            shell={shell}
            cwd={cwd}
            disabled={offlineCachedMode || Boolean(site.archived_at)}
            opsecEnabled={opsecEnabled}
            opsecDisabling={opsecDisabling}
            onDisableOpsec={() => disableOpsec(false)}
            siteRuntime={site.runtime}
            hostTrack={ptyHostTrack}
            streamCapable={ptyStreamCapable}
          />
        </div>
      ) : (
        <>
          {/* Flat Single-Surface Transcript Pane (zero nested cards) */}
          <ScrollArea
            className="min-h-0 flex-1 rounded-xl border border-border bg-card"
            viewportRef={scrollRef}
            viewportClassName="flex flex-col font-mono text-xs"
            viewportProps={{ 'data-testid': 'terminal-transcript', role: 'log' }}
            landmarks={landmarks}
            searchMatches={searchMatches}
          >
            {historyLoading && entries.length === 0 ? (
              <div className="flex flex-1 items-center justify-center p-8">
                <Spinner className="size-4" />
              </div>
            ) : entries.length === 0 && !activeExecution ? (
              <div className="flex flex-1 items-center justify-center p-4">
                <EmptyState
                  size="page"
                  className="font-sans"
                  icon={{ name: offlineCachedMode ? 'offline' : 'terminal', tone: 'accent' }}
                  title={offlineCachedMode ? t('term.cached_empty_title') : t('term.empty_title')}
                  description={
                    offlineCachedMode ? t('term.cached_empty_desc') : t('empty.term_desc')
                  }
                  actions={
                    offlineCachedMode && onReconnect
                      ? [
                          {
                            label: t('ws.reconnect'),
                            onClick: onReconnect,
                            variant: 'secondary',
                            icon: RefreshIcon,
                            busy: reconnecting,
                          },
                        ]
                      : undefined
                  }
                />
              </div>
            ) : displayedEntries.length === 0 && !activeExecution ? (
              <div className="flex flex-1 items-center justify-center p-4">
                <EmptyState
                  size="page"
                  announce
                  className="font-sans"
                  icon={{ name: 'search', tone: 'accent' }}
                  title={t('empty.term_no_match', { query: outputFilter.trim() })}
                  description={t('empty.term_filter_desc')}
                  actions={[
                    {
                      label: t('empty.clear_filter'),
                      onClick: () => setOutputFilter(''),
                      variant: 'secondary',
                    },
                  ]}
                />
              </div>
            ) : effectiveClearAnchor > 0 ? (
              <>
                {entriesBeforeClear.map(renderEntryBlock)}
                <div
                  ref={currentScreenRef}
                  data-testid="terminal-current-screen"
                  className="flex shrink-0 flex-col"
                  style={{ minHeight: `${screenViewportHeight}px` }}
                >
                  <div
                    data-testid="terminal-clear-divider"
                    className="flex shrink-0 items-center gap-2 border-b border-border/60 bg-muted/25 px-4 py-2 font-sans text-2xs text-muted-foreground select-none"
                  >
                    <span className="h-px flex-1 bg-border" />
                    <span>{t('term.clear_screen_divider')}</span>
                    <span className="h-px flex-1 bg-border" />
                  </div>
                  {entriesAfterClear.map(renderEntryBlock)}
                  {renderActiveExecutionBlock()}
                </div>
              </>
            ) : (
              <>
                {displayedEntries.map(renderEntryBlock)}
                {renderActiveExecutionBlock()}
              </>
            )}
          </ScrollArea>

          <div
            className="flex shrink-0 flex-col gap-2 rounded-2xl border border-border bg-card p-3"
            data-testid="terminal-command-card"
          >
            {privilegeEnabled && <PrivilegeBar controller={privilegeController} embedded />}

            <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-2xs">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
                <div
                  className={cn(
                    'flex min-w-0 items-center gap-2',
                    editingCwd && !offlineCachedMode && 'flex-1'
                  )}
                  data-testid="terminal-prompt-context"
                  aria-label={promptContext}
                >
                  {interactiveIdentity ? (
                    <>
                      <TerminalIdentitySelector
                        username={username}
                        identity={identity}
                        view={privilegeController.view}
                        onIdentityChange={(next) =>
                          void privilegeController.savePreferences({ command_identity: next })
                        }
                      />
                      <span className="shrink-0">@</span>
                    </>
                  ) : (
                    promptUsername && <span className="shrink-0">{promptUsername}@</span>
                  )}
                  {editingCwd && !offlineCachedMode ? (
                    <form
                      className="flex min-w-0 max-w-md flex-1 items-center gap-1"
                      onSubmit={(e) => {
                        e.preventDefault();
                        handleCommitCwdEdit();
                      }}
                    >
                      <InputGroup size="sm" className="flex-1 bg-background">
                        <InputGroupAddon align="inline-start">
                          <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-4" />
                        </InputGroupAddon>
                        <InputGroupInput
                          ref={cwdInputRef}
                          aria-label={t('term.cwd_input_aria')}
                          data-testid="terminal-cwd-input"
                          className="font-mono text-xs"
                          value={cwdDraft}
                          onChange={(e) => setCwdDraft(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Escape') {
                              e.preventDefault();
                              setEditingCwd(false);
                            }
                          }}
                        />
                        <InputGroupAddon align="inline-end" className="gap-1 pr-1">
                          <InputGroupButton
                            type="submit"
                            size="icon-xs"
                            aria-label={t('term.cwd_save')}
                            data-testid="terminal-cwd-save"
                            className="text-status-ok hover:text-status-ok"
                          >
                            <HugeiconsIcon icon={Tick02Icon} strokeWidth={2} className="size-4" />
                          </InputGroupButton>
                          <InputGroupButton
                            type="button"
                            size="icon-xs"
                            aria-label={t('term.cwd_cancel')}
                            data-testid="terminal-cwd-cancel"
                            onClick={() => setEditingCwd(false)}
                          >
                            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
                          </InputGroupButton>
                        </InputGroupAddon>
                      </InputGroup>
                    </form>
                  ) : offlineCachedMode && !cwd ? (
                    <span className="inline-flex h-6 max-w-64 items-center gap-1 rounded-sm px-1 font-mono text-2xs">
                      <HugeiconsIcon
                        icon={Folder01Icon}
                        strokeWidth={2}
                        className="size-4 shrink-0"
                      />
                      <span className="truncate" data-testid="terminal-cwd">
                        {cwdLabel}
                      </span>
                    </span>
                  ) : (
                    <DropdownMenu>
                      <TooltipLabel
                        content={cwd.trim() ? cwd : t('term.default_cwd_title')}
                        side="bottom"
                      >
                        <DropdownMenuTrigger
                          render={
                            <button
                              type="button"
                              data-testid="terminal-cwd-trigger"
                              className="inline-flex h-6 max-w-64 shrink-0 cursor-pointer items-center gap-1 rounded-sm px-1 font-mono text-2xs transition-colors hover:bg-muted/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 data-popup-open:bg-muted/60"
                            />
                          }
                        >
                          <HugeiconsIcon
                            icon={Folder01Icon}
                            strokeWidth={2}
                            className="size-4 shrink-0"
                          />
                          <span className="truncate" data-testid="terminal-cwd">
                            {cwdLabel}
                          </span>
                          <HugeiconsIcon
                            icon={ArrowDown01Icon}
                            strokeWidth={2}
                            className="size-3 shrink-0"
                          />
                        </DropdownMenuTrigger>
                      </TooltipLabel>
                      <DropdownMenuContent align="start" className="min-w-64">
                        {!offlineCachedMode && (
                          <DropdownMenuItem
                            data-testid="terminal-cwd-edit"
                            onClick={() => {
                              setCwdDraft(cwd);
                              setEditingCwd(true);
                            }}
                          >
                            <HugeiconsIcon
                              icon={PencilEdit01Icon}
                              strokeWidth={2}
                              className="size-4"
                            />
                            {t('term.cwd_edit_action')}
                          </DropdownMenuItem>
                        )}
                        {cwd && (
                          <DropdownMenuItem
                            data-testid="terminal-cwd-copy"
                            onClick={() => {
                              void copyText(cwd).then((ok) => {
                                if (ok) pushToast(t('term.toast_copied_cwd'), 'success');
                              });
                              focusPromptAtEnd();
                            }}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                            {t('term.cwd_copy')}
                          </DropdownMenuItem>
                        )}
                        {cwd && onOpenPathInFiles && (
                          <DropdownMenuItem
                            data-testid="terminal-cwd-open"
                            onClick={() => onOpenPathInFiles(cwd)}
                          >
                            <HugeiconsIcon
                              icon={FolderOpenIcon}
                              strokeWidth={2}
                              className="size-4"
                            />
                            {t('term.open_cwd_in_files')}
                          </DropdownMenuItem>
                        )}
                        {!offlineCachedMode && defaultCwd && cwd !== defaultCwd && (
                          <>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem
                              data-testid="terminal-cwd-reset"
                              onClick={() => {
                                setCwd(defaultCwd);
                                onUpdatePreferencesRef.current?.({ cwd: '' });
                                focusPromptAtEnd();
                              }}
                            >
                              <HugeiconsIcon
                                icon={RefreshIcon}
                                strokeWidth={2}
                                className="size-4"
                              />
                              {t('term.cwd_reset_default')}
                            </DropdownMenuItem>
                          </>
                        )}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  )}
                </div>

                {offlineCachedMode && entries.length > 0 && (
                  <span
                    data-testid="terminal-cached-notice"
                    className="ml-1 inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-status-warn/30 bg-status-warn/8 px-2 font-sans text-2xs font-medium text-status-warn"
                  >
                    <HugeiconsIcon icon={Database01Icon} strokeWidth={2} className="size-4" />
                    <span className="tabular-nums">
                      {t('term.cached_inline_count', { count: entries.length })}
                    </span>
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2 font-sans">
                {!offlineCachedMode && (
                  <span className="text-2xs text-muted-foreground">
                    {t('term.prompt_hint_multiline')}
                  </span>
                )}
              </div>
            </div>

            <form
              className="flex items-end gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                handleButtonClick(() => {
                  void runCommand();
                });
              }}
            >
              <InputGroup
                size="sm"
                className="min-h-7 flex-1 items-start border-0 bg-background ring-1 ring-input ring-inset"
              >
                <InputGroupAddon
                  align="inline-start"
                  className="pt-1 pl-3 font-mono leading-5 font-semibold text-primary"
                >
                  $
                </InputGroupAddon>
                <InputGroupTextarea
                  ref={inputRef}
                  rows={1}
                  aria-label={t('term.cmd_input_aria')}
                  className="min-h-7 py-1 font-mono text-xs leading-5"
                  data-testid="terminal-cmd-input"
                  value={cmdInput}
                  onChange={(e) => setCmdInput(e.target.value)}
                  onKeyDown={handleKeyDown}
                  disabled={running || offlineCachedMode}
                  placeholder={
                    offlineCachedMode ? t('term.cached_input_placeholder') : t('term.placeholder')
                  }
                  // oxlint-disable-next-line jsx-a11y/no-autofocus -- non-modal terminal command input
                  autoFocus={!offlineCachedMode}
                />
              </InputGroup>
              {running && (
                <Button
                  type="button"
                  size="sm"
                  variant="destructive"
                  data-testid="terminal-abort-btn"
                  onClick={handleAbortCommand}
                >
                  <HugeiconsIcon icon={StopIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('term.cancel')}
                  <span className="ml-1 font-mono text-2xs opacity-85">{ABORT_SHORTCUT}</span>
                </Button>
              )}
              <Button
                type="submit"
                size="sm"
                data-testid="terminal-run-btn"
                data-local-click-recovery="true"
                disabled={offlineCachedMode || running || !cmdInput.trim()}
                onMouseDown={preservePromptFocusOnMouseDown}
                onMouseUp={(e) =>
                  handleButtonMouseUp(e, () => {
                    void runCommand();
                  })
                }
              >
                {showRunSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('term.run')}
              </Button>
            </form>
          </div>
        </>
      )}
      <CodeOperationsDialog
        site={site}
        cwd={cwd}
        operation={codeOperation}
        onOpenChange={(open) => {
          if (!open) setCodeOperation(null);
        }}
        onCompleted={handleCodeOperationCompleted}
      />
    </div>
  );
};
