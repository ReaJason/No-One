import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Folder01Icon,
  PlayIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { TerminalWireframe } from '@/components/empty/EmptyWireframes';
import { Button } from '@/components/ui/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import {
  ScrollArea,
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollLandmark,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { saveFileWithPicker } from '@/lib/saveFile';
import { extractSentencePreview, getEffectiveCssZoom } from '@/lib/scrollManager';
import type {
  CmdExecEncoding,
  CmdExecHistoryEntry,
  CmdExecResponse,
  RuntimeType,
  Site,
} from '@/types';

export type TerminalShell = 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';
export type TerminalEncoding = CmdExecEncoding;

const ENCODING_LABELS: Record<string, string> = {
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
};

function formatEncodingLabel(enc?: string): string {
  if (!enc) return '';
  return ENCODING_LABELS[enc.toLowerCase()] || enc.toUpperCase();
}

export interface TerminalTranscriptEntry {
  id: number;
  cmd: string;
  cwdBefore: string;
  timestamp: string;
  response?: CmdExecResponse;
  error?: string;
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
      timestamp: formatHistoryTimestamp(item.created_at),
    };
    if (item.error_message) {
      base.error = item.error_message;
    } else {
      base.response = {
        exit_code: item.exit_code ?? 0,
        stdout: item.stdout || '',
        stderr: item.stderr || '',
        cwd: item.cwd_after || item.cwd_before || '',
        backend: item.backend || '',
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
  encoding: TerminalEncoding;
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
    encoding: 'auto',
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
  defaultCwd?: string;
  osFamily?: string;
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

export const TerminalView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  defaultCwd = '',
  osFamily = '',
  onOpenPathInFiles,
  session,
  onSessionChange,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t } = useI18n();
  const [cwd, setCwd] = useState(() => session?.cwd || defaultCwd);
  const [cmdInput, setCmdInput] = useState('');
  const [outputFilter, setOutputFilter] = useState('');
  const [shell, setShell] = useState<TerminalShell>(() => session?.shell || 'auto');
  const [encoding, setEncoding] = useState<TerminalEncoding>(() => session?.encoding || 'auto');
  const [timeoutMs, setTimeoutMs] = useState(() => session?.timeoutMs || 10000);
  const [running, setRunning] = useState(false);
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
  const [clearingHistory, setClearingHistory] = useState(false);
  const [history, setHistory] = useState<string[]>(() => session?.history || []);
  const [historyIdx, setHistoryIdx] = useState<number>(-1);

  const entryIdRef = useRef(session?.nextEntryId || 1);
  const execAbortRef = useRef<AbortController | null>(null);
  const prevSiteIdRef = useRef(site.id);
  const onSessionChangeRef = useRef(onSessionChange);
  onSessionChangeRef.current = onSessionChange;
  const runningRef = useRef(false);
  const wasRunningRef = useRef(false);
  const windowMouseDownRef = useRef(false);
  const lastOrphanUpAtRef = useRef(0);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (prevSiteIdRef.current === site.id) return;
    prevSiteIdRef.current = site.id;
    setEntries([]);
    setClearAnchorIndex(0);
    setClearNonce(0);
    setLoadedSiteId(undefined);
    setHistory([]);
    setHistoryIdx(-1);
    setCmdInput('');
    setCwd(defaultCwd);
    setShell('auto');
    setEncoding('auto');
    setTimeoutMs(10000);
    entryIdRef.current = 1;
  }, [site.id, defaultCwd]);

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
          // Preserve any commands executed while history was loading.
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
        if (mapped.lastCwd) {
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
      encoding,
      timeoutMs,
      entries,
      clearAnchorIndex,
      history,
      nextEntryId: entryIdRef.current,
    });
  }, [loadedSiteId, cwd, shell, encoding, timeoutMs, entries, clearAnchorIndex, history]);

  useEffect(() => {
    if (!cwd && defaultCwd) {
      setCwd(defaultCwd);
    }
  }, [defaultCwd, cwd]);

  const measureScreenHeight = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    // Subtract p-4 vertical padding (32px) so the current-screen container fills one clean viewport.
    const nextHeight = Math.max(160, el.clientHeight - 32);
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

  const isWindowsTarget = osFamily.toLowerCase() === 'windows';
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
        entry.error || '',
        entry.response?.stdout || '',
        entry.response?.stderr || '',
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
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);
  const [landmarks, setLandmarks] = useState<ScrollLandmark[]>([]);
  const [searchMatches, setSearchMatches] = useState<ScrollSearchMatch[]>([]);

  useEffect(() => {
    setActiveMatchIdx(0);
  }, [outputFilter, displayedEntries.length]);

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
        const nextMatches = collectDomSearchMatches(
          viewport,
          'mark[data-scroll-match="true"]',
          activeMatchIdx,
          (idx) => setActiveMatchIdx(idx),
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
  }, [displayedEntries, entries, effectiveClearAnchor, hasFilter, activeMatchIdx]);

  function handleAbortCommand() {
    execAbortRef.current?.abort();
  }

  async function handleExportTranscript() {
    if (entries.length === 0) return;
    const text = entries
      .map((e) => {
        const header = `[${e.timestamp}] ${e.cwdBefore || '~'} $ ${e.cmd}`;
        if (e.error) return `${header}\nERROR: ${e.error}`;
        const out = [e.response?.stdout, e.response?.stderr].filter(Boolean).join('\n');
        return `${header}\n${out}`;
      })
      .join('\n\n');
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

  function handleClearScreen() {
    if (entries.length === 0) return;
    setOutputFilter('');
    measureScreenHeight();
    setClearAnchorIndex(entries.length);
    setClearNonce((n) => n + 1);
  }

  async function handleClearHistory() {
    if (offlineCachedMode || clearingHistory || entries.length === 0) return;
    setClearingHistory(true);
    try {
      await api.clearCmdExecHistory(site.id);
      setEntries([]);
      setClearAnchorIndex(0);
      setClearNonce(0);
      setHistory([]);
      setHistoryIdx(-1);
      setOutputFilter('');
      pushToast(t('term.toast_cleared_history'), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setClearingHistory(false);
    }
  }

  async function runCommand(rawCmd?: string) {
    if (offlineCachedMode) return;
    const cmd = (rawCmd !== undefined ? rawCmd : cmdInput).trim();
    if (!cmd || runningRef.current) return;

    if (cmd === 'clear' || cmd === 'cls') {
      setCmdInput('');
      handleClearScreen();
      return;
    }

    const cwdBefore = cwd;
    setCmdInput('');
    setHistory((prev) => (prev[prev.length - 1] === cmd ? prev : [...prev.slice(-99), cmd]));
    setHistoryIdx(-1);
    runningRef.current = true;
    setRunning(true);

    const id = entryIdRef.current++;
    const ts = new Date().toLocaleTimeString();
    const ctrl = new AbortController();
    execAbortRef.current = ctrl;

    try {
      const resp = await api.cmdExec(
        site.id,
        {
          cmd,
          cwd: cwdBefore || undefined,
          shell,
          encoding,
          timeout_ms: timeoutMs,
        },
        ctrl.signal
      );
      if (resp.cwd) {
        setCwd(resp.cwd);
      }
      setEntries((prev) => [
        ...prev,
        { id, cmd, cwdBefore: resp.cwd || cwdBefore, timestamp: ts, response: resp },
      ]);
    } catch (err) {
      setEntries((prev) => [
        ...prev,
        { id, cmd, cwdBefore, timestamp: ts, error: formatErrorHint(err) },
      ]);
    } finally {
      if (execAbortRef.current === ctrl) execAbortRef.current = null;
      runningRef.current = false;
      setRunning(false);
    }
  }

  function handleKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'Enter') {
      e.preventDefault();
      void runCommand();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'l') {
      e.preventDefault();
      handleClearScreen();
      return;
    }
    if (e.key === 'ArrowUp') {
      if (history.length === 0) return;
      e.preventDefault();
      const nextIdx = historyIdx < 0 ? history.length - 1 : Math.max(0, historyIdx - 1);
      setHistoryIdx(nextIdx);
      setCmdInput(history[nextIdx] || '');
    } else if (e.key === 'ArrowDown') {
      if (historyIdx < 0) return;
      e.preventDefault();
      if (historyIdx >= history.length - 1) {
        setHistoryIdx(-1);
        setCmdInput('');
      } else {
        const nextIdx = historyIdx + 1;
        setHistoryIdx(nextIdx);
        setCmdInput(history[nextIdx] || '');
      }
    }
  }

  function handleTerminalKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
    if (e.ctrlKey && !e.metaKey && !e.altKey && e.key.toLowerCase() === 'l') {
      e.preventDefault();
      handleClearScreen();
    }
  }

  function highlightTerminalText(text: string, query: string): React.ReactNode {
    const trimmed = query.trim();
    if (!trimmed) return text;
    const lower = text.toLowerCase();
    const q = trimmed.toLowerCase();
    if (!lower.includes(q)) return text;
    const parts: React.ReactNode[] = [];
    let cursor = 0;
    let idx = lower.indexOf(q, cursor);
    let keyIdx = 0;
    while (idx >= 0) {
      if (idx > cursor) parts.push(text.slice(cursor, idx));
      parts.push(
        <mark
          key={keyIdx++}
          data-scroll-match="true"
          className="rounded bg-status-warn/30 px-0 text-foreground"
        >
          {text.slice(idx, idx + trimmed.length)}
        </mark>
      );
      cursor = idx + trimmed.length;
      idx = lower.indexOf(q, cursor);
    }
    if (cursor < text.length) parts.push(text.slice(cursor));
    return parts;
  }

  function renderEntryCard(entry: TerminalTranscriptEntry) {
    const resp = entry.response;
    const okExit = resp && !resp.timed_out && resp.exit_code === 0;
    const combinedOutput = [resp?.stdout || '', resp?.stderr || ''].filter(Boolean).join('\n');
    const outputLines = combinedOutput ? combinedOutput.split('\n').length : 0;
    const entryPreview = extractSentencePreview(entry.error || combinedOutput, 40, 140);
    const entryTag = entry.error
      ? t('term.exit_code', { code: resp?.exit_code ?? 1 })
      : resp && !okExit
        ? resp.timed_out
          ? t('term.timeout_badge')
          : t('term.exit_code', { code: resp.exit_code })
        : outputLines > 1
          ? `${outputLines} lines`
          : '';

    return (
      <div
        key={entry.id}
        data-terminal-entry-id={entry.id}
        data-terminal-entry-cmd={`$ ${entry.cmd}`}
        data-terminal-entry-preview={entryPreview}
        data-terminal-entry-tag={entryTag}
        className="flex shrink-0 flex-col gap-2 rounded-md border border-border/60 bg-background/80 p-3"
        data-testid="terminal-entry"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/40 pb-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2 select-text">
            <span className="text-primary">{entry.cwdBefore || '~'}</span>
            <span className="text-muted-foreground">$</span>
            <span className="font-semibold text-foreground wrap-anywhere">
              {hasFilter ? highlightTerminalText(entry.cmd, outputFilter) : entry.cmd}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-2 text-[10px]">
            {resp && (
              <>
                <span
                  className={cn(
                    'rounded-sm px-2 py-1 font-medium',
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
                <span className="text-muted-foreground">{resp.backend}</span>
                {resp.encoding && (
                  <span
                    data-testid="terminal-entry-encoding"
                    className={cn(
                      resp.encoding !== 'utf-8'
                        ? 'rounded-sm bg-muted px-2 py-1 font-medium text-foreground'
                        : 'text-muted-foreground'
                    )}
                  >
                    {formatEncodingLabel(resp.encoding)}
                  </span>
                )}
                <span className="tabular-nums text-muted-foreground">
                  {resp.duration_ms}
                  {'\u00A0'}ms
                </span>
              </>
            )}
            {combinedOutput && (
              <TooltipLabel content={t('term.copy_output')}>
                <button
                  type="button"
                  aria-label={t('term.copy_output')}
                  data-local-click-recovery="true"
                  className="cursor-pointer text-muted-foreground hover:text-foreground"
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
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                </button>
              </TooltipLabel>
            )}
            <span className="tabular-nums text-muted-foreground/70">{entry.timestamp}</span>
          </div>
        </div>

        {entry.error ? (
          <div className="flex items-start gap-2 font-sans text-xs text-destructive">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
            <span className="break-words select-text">{entry.error}</span>
          </div>
        ) : (
          <>
            {resp?.stdout && (
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-80"
                viewportClassName="noone-log-text pr-4 pb-4 whitespace-pre-wrap wrap-anywhere leading-relaxed text-foreground"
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
                viewportClassName="noone-log-text p-2 pr-4 pb-4 whitespace-pre-wrap wrap-anywhere leading-relaxed text-destructive"
                viewportProps={{ 'data-terminal-match-tag': 'stderr' }}
                padContent={false}
              >
                {hasFilter ? highlightTerminalText(resp.stderr, outputFilter) : resp.stderr}
              </ScrollArea>
            )}
            {resp && !resp.stdout && !resp.stderr && (
              <div className="font-sans text-[11px] italic text-muted-foreground">
                {t('term.no_output')}
              </div>
            )}
            {resp?.truncated && (
              <div className="font-sans text-[11px] text-status-warn">{t('term.truncated')}</div>
            )}
          </>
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
      {/* Top Control Strip */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          {onOpenPathInFiles && cwd ? (
            <TooltipLabel content={t('term.open_cwd_in_files')} side="bottom">
              <button
                type="button"
                onClick={() => onOpenPathInFiles(cwd)}
                className="inline-flex cursor-pointer items-center gap-2 rounded-md bg-muted/60 px-2 py-1 font-mono text-xs text-foreground transition-colors hover:bg-muted hover:text-primary"
              >
                <HugeiconsIcon
                  icon={Folder01Icon}
                  strokeWidth={2}
                  className="size-3.5 text-primary"
                />
                <span className="max-w-md truncate" data-testid="terminal-cwd">
                  {cwd}
                </span>
              </button>
            </TooltipLabel>
          ) : (
            <span className="inline-flex items-center gap-2 rounded-md bg-muted/60 px-2 py-1 font-mono text-xs text-foreground">
              <HugeiconsIcon
                icon={Folder01Icon}
                strokeWidth={2}
                className="size-3.5 text-primary"
              />
              {cwd ? (
                <TruncatedTooltip
                  className="max-w-md"
                  data-testid="terminal-cwd"
                  content={cwd}
                  side="bottom"
                >
                  {cwd}
                </TruncatedTooltip>
              ) : (
                <TooltipLabel
                  content={t('term.default_cwd_title')}
                  side="bottom"
                  touchBehavior="tap"
                >
                  <span
                    tabIndex={0}
                    className="max-w-md truncate rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                    data-testid="terminal-cwd"
                  >
                    {t('term.default_cwd_label')}
                  </span>
                </TooltipLabel>
              )}
            </span>
          )}
          {defaultCwd && cwd !== defaultCwd && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-local-click-recovery="true"
              onMouseDown={preservePromptFocusOnMouseDown}
              onMouseUp={(e) => handleButtonMouseUp(e, () => setCwd(defaultCwd))}
              onClick={() => handleButtonClick(() => setCwd(defaultCwd))}
            >
              {t('common.reset')}
            </Button>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {entries.length > 0 && (
            <InputGroup size="sm" className="w-40">
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
              </InputGroupAddon>
              <InputGroupInput
                value={outputFilter}
                onChange={(e) => setOutputFilter(e.target.value)}
                placeholder={t('term.filter_placeholder')}
              />
            </InputGroup>
          )}
          <div className="flex items-center gap-2">
            <label
              htmlFor="terminal-interpreter-select"
              className="text-[11px] text-muted-foreground"
            >
              {t('term.interpreter')}
            </label>
            <NativeSelect
              id="terminal-interpreter-select"
              size="sm"
              aria-label={t('term.interpreter')}
              data-testid="terminal-interpreter-select"
              value={shell}
              disabled={offlineCachedMode}
              onChange={(e) => setShell(e.target.value as typeof shell)}
            >
              <NativeSelectOption value="auto">
                {t('term.interpreter_auto_short')}
              </NativeSelectOption>
              <NativeSelectOption value="sh">/bin/sh</NativeSelectOption>
              <NativeSelectOption value="bash">/bin/bash</NativeSelectOption>
              <NativeSelectOption value="cmd">cmd.exe</NativeSelectOption>
              <NativeSelectOption value="powershell">PowerShell</NativeSelectOption>
            </NativeSelect>
          </div>

          <div className="flex items-center gap-2">
            <label htmlFor="terminal-encoding-select" className="text-[11px] text-muted-foreground">
              {t('term.encoding')}
            </label>
            <NativeSelect
              id="terminal-encoding-select"
              size="sm"
              aria-label={t('term.encoding')}
              data-testid="terminal-encoding-select"
              value={encoding}
              disabled={offlineCachedMode}
              onChange={(e) => setEncoding(e.target.value as TerminalEncoding)}
            >
              <NativeSelectOption value="auto">{t('term.encoding_auto_short')}</NativeSelectOption>
              <NativeSelectOption value="utf-8">UTF-8</NativeSelectOption>
              <NativeSelectOption value="gbk">GBK</NativeSelectOption>
              <NativeSelectOption value="gb18030">GB18030</NativeSelectOption>
              <NativeSelectOption value="big5">Big5</NativeSelectOption>
              <NativeSelectOption value="shift_jis">Shift_JIS</NativeSelectOption>
              <NativeSelectOption value="euc-kr">EUC-KR</NativeSelectOption>
              <NativeSelectOption value="utf-16le">UTF-16LE</NativeSelectOption>
              <NativeSelectOption value="windows-1252">Windows-1252</NativeSelectOption>
            </NativeSelect>
          </div>

          <div className="flex items-center gap-2">
            <span id="terminal-timeout-label" className="text-[11px] text-muted-foreground">
              {t('term.timeout')}
            </span>
            <SegmentedControl
              size="xs"
              aria-labelledby="terminal-timeout-label"
              data-testid="terminal-timeout-select"
              value={String(timeoutMs)}
              onValueChange={(v) => setTimeoutMs(Number(v))}
            >
              <SegmentedControlItem value="5000" data-testid="terminal-timeout-5000">
                5s
              </SegmentedControlItem>
              <SegmentedControlItem value="10000" data-testid="terminal-timeout-10000">
                10s
              </SegmentedControlItem>
              <SegmentedControlItem value="25000" data-testid="terminal-timeout-25000">
                25s
              </SegmentedControlItem>
              <SegmentedControlItem value="60000" data-testid="terminal-timeout-60000">
                60s
              </SegmentedControlItem>
            </SegmentedControl>
          </div>

          <Button
            type="button"
            size="sm"
            variant="ghost"
            disabled={entries.length === 0}
            onClick={() => void handleExportTranscript()}
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('term.export_log')}
          </Button>

          <Button
            type="button"
            size="sm"
            variant="ghost"
            data-testid="terminal-clear-btn"
            data-local-click-recovery="true"
            disabled={offlineCachedMode || entries.length === 0 || clearingHistory}
            onMouseDown={preservePromptFocusOnMouseDown}
            onMouseUp={(e) => handleButtonMouseUp(e, () => void handleClearHistory())}
            onClick={() => handleButtonClick(() => void handleClearHistory())}
          >
            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
            {t('term.clear_history')}
          </Button>
        </div>
      </div>

      {/* Quick Presets */}
      {!offlineCachedMode && (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <span className="text-[11px] text-muted-foreground">{t('term.presets')}:</span>
          {presets.map((p) => (
            <button
              key={p.cmd}
              type="button"
              disabled={running}
              data-local-click-recovery="true"
              onMouseDown={preservePromptFocusOnMouseDown}
              onMouseUp={(e) =>
                handleButtonMouseUp(e, () => {
                  void runCommand(p.cmd);
                })
              }
              onClick={() =>
                handleButtonClick(() => {
                  void runCommand(p.cmd);
                })
              }
              className="cursor-pointer select-none rounded-sm border border-border/70 bg-muted/25 px-2 py-1 font-mono text-[11px] text-muted-foreground transition-colors hover:border-primary/50 hover:text-foreground disabled:opacity-50"
            >
              {p.label}
            </button>
          ))}
        </div>
      )}

      {offlineCachedMode && entries.length > 0 && (
        <div
          data-testid="terminal-cached-notice"
          className="shrink-0 rounded-lg border border-status-warn/30 bg-status-warn/5 px-3 py-2 text-xs text-status-warn"
        >
          {t('term.cached_banner', { count: entries.length })}
        </div>
      )}

      {/* Transcript Pane */}
      <ScrollArea
        className="min-h-0 flex-1 rounded-2xl border border-border/70 bg-muted/20"
        viewportRef={scrollRef}
        viewportClassName="flex flex-col gap-3 p-4 font-mono text-xs"
        viewportProps={{ 'data-testid': 'terminal-transcript' }}
        landmarks={landmarks}
        searchMatches={searchMatches}
      >
        {historyLoading && entries.length === 0 ? (
          <div className="flex flex-1 items-center justify-center">
            <Spinner className="size-4" />
          </div>
        ) : entries.length === 0 ? (
          <EmptyState
            size="page"
            className="font-sans"
            icon={{ name: offlineCachedMode ? 'offline' : 'terminal', tone: 'accent' }}
            title={offlineCachedMode ? t('term.cached_empty_title') : t('term.empty_title')}
            description={offlineCachedMode ? t('term.cached_empty_desc') : t('empty.term_desc')}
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
        ) : displayedEntries.length === 0 ? (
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
        ) : effectiveClearAnchor > 0 ? (
          <>
            {entriesBeforeClear.map(renderEntryCard)}
            <div
              data-testid="terminal-current-screen"
              className="flex shrink-0 flex-col gap-3"
              style={{ minHeight: `${screenViewportHeight}px` }}
            >
              <div
                data-testid="terminal-clear-divider"
                className="flex shrink-0 items-center gap-2 py-1 font-sans text-[11px] text-muted-foreground/70 select-none"
              >
                <span className="h-px flex-1 bg-border/60" />
                <span>{t('term.clear_screen_divider')}</span>
                <span className="h-px flex-1 bg-border/60" />
              </div>
              {entriesAfterClear.map(renderEntryCard)}
              {running && (
                <div className="flex shrink-0 items-center gap-2 px-1 font-sans text-xs text-muted-foreground">
                  <Spinner className="size-3.5" />
                  <span>{t('term.running')}</span>
                </div>
              )}
            </div>
          </>
        ) : (
          displayedEntries.map(renderEntryCard)
        )}

        {running && effectiveClearAnchor === 0 && (
          <div className="flex shrink-0 items-center gap-2 px-1 font-sans text-xs text-muted-foreground">
            <Spinner className="size-3.5" />
            <span>{t('term.running')}</span>
          </div>
        )}
      </ScrollArea>

      {/* Prompt Bar */}
      <form
        className="flex shrink-0 items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          handleButtonClick(() => {
            void runCommand();
          });
        }}
      >
        <InputGroup className="h-9 flex-1 bg-background">
          <InputGroupAddon
            align="inline-start"
            className="pl-3 font-mono font-semibold text-primary"
          >
            $
          </InputGroupAddon>
          <InputGroupInput
            ref={inputRef}
            className="h-full font-mono text-xs"
            data-testid="terminal-cmd-input"
            value={cmdInput}
            onChange={(e) => setCmdInput(e.target.value)}
            onKeyDown={handleKeyDown}
            disabled={running || offlineCachedMode}
            placeholder={
              offlineCachedMode ? t('term.cached_input_placeholder') : t('term.placeholder')
            }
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
            {t('term.cancel')}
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
  );
};
