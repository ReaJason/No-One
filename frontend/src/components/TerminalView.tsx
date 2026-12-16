import React, { useEffect, useMemo, useRef, useState } from 'react';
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
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { saveFileWithPicker } from '@/lib/saveFile';
import type { CmdExecResponse, RuntimeType, Site } from '@/types';

export type TerminalShell = 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';

export interface TerminalTranscriptEntry {
  id: number;
  cmd: string;
  cwdBefore: string;
  timestamp: string;
  response?: CmdExecResponse;
  error?: string;
}

export interface TerminalSessionState {
  cwd: string;
  shell: TerminalShell;
  timeoutMs: number;
  entries: TerminalTranscriptEntry[];
  history: string[];
  nextEntryId: number;
}

export function createInitialTerminalSession(defaultCwd = ''): TerminalSessionState {
  return {
    cwd: defaultCwd,
    shell: 'auto',
    timeoutMs: 10000,
    entries: [],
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
  const [timeoutMs, setTimeoutMs] = useState(() => session?.timeoutMs || 10000);
  const [running, setRunning] = useState(false);
  const showRunSpinner = useDelayedLoading(running);
  const [entries, setEntries] = useState<TerminalTranscriptEntry[]>(() => session?.entries || []);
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
    setHistory([]);
    setHistoryIdx(-1);
    setCmdInput('');
    setCwd(defaultCwd);
    setShell('auto');
    setTimeoutMs(10000);
    entryIdRef.current = 1;
  }, [site.id, defaultCwd]);

  useEffect(() => {
    onSessionChangeRef.current?.({
      cwd,
      shell,
      timeoutMs,
      entries,
      history,
      nextEntryId: entryIdRef.current,
    });
  }, [cwd, shell, timeoutMs, entries, history]);

  useEffect(() => {
    if (!cwd && defaultCwd) {
      setCwd(defaultCwd);
    }
  }, [defaultCwd, cwd]);

  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
    }
  }, [entries.length, running]);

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

  if (site.archived_at) {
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

  if (offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        data-testid="terminal-offline-notice"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('empty.offline_tool', { tool: t('nav.terminal') })}
        description={t('empty.offline_tool_desc')}
        actions={
          onReconnect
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

  async function runCommand(rawCmd?: string) {
    const cmd = (rawCmd !== undefined ? rawCmd : cmdInput).trim();
    if (!cmd || runningRef.current) return;

    if (cmd === 'clear' || cmd === 'cls') {
      setEntries([]);
      setCmdInput('');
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
      setEntries([]);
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

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3" data-testid="terminal-view">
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
            disabled={entries.length === 0}
            onMouseDown={preservePromptFocusOnMouseDown}
            onMouseUp={(e) => handleButtonMouseUp(e, () => setEntries([]))}
            onClick={() => handleButtonClick(() => setEntries([]))}
          >
            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
            {t('term.clear')}
          </Button>
        </div>
      </div>

      {/* Quick Presets */}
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

      {/* Transcript Pane */}
      <div
        ref={scrollRef}
        className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto rounded-2xl border border-border/70 bg-muted/20 p-4 font-mono text-xs"
        data-testid="terminal-transcript"
      >
        {entries.length === 0 ? (
          <EmptyState
            size="page"
            className="font-sans"
            icon={{ name: 'terminal', tone: 'accent' }}
            title={t('term.empty_title')}
            description={t('empty.term_desc')}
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
        ) : (
          displayedEntries.map((entry) => {
            const resp = entry.response;
            const okExit = resp && !resp.timed_out && resp.exit_code === 0;
            const combinedOutput = [resp?.stdout || '', resp?.stderr || '']
              .filter(Boolean)
              .join('\n');

            return (
              <div
                key={entry.id}
                className="flex shrink-0 flex-col gap-2 rounded-md border border-border/60 bg-background/80 p-3"
                data-testid="terminal-entry"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/40 pb-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="text-primary">{entry.cwdBefore || '~'}</span>
                    <span className="text-muted-foreground">$</span>
                    <span className="font-semibold text-foreground wrap-anywhere">{entry.cmd}</span>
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
                    <HugeiconsIcon
                      icon={AlertCircleIcon}
                      strokeWidth={2}
                      className="size-4 shrink-0"
                    />
                    <span className="break-words">{entry.error}</span>
                  </div>
                ) : (
                  <>
                    {resp?.stdout && (
                      <pre className="noone-log-text max-h-80 overflow-auto whitespace-pre-wrap wrap-anywhere leading-relaxed text-foreground">
                        {resp.stdout}
                      </pre>
                    )}
                    {resp?.stderr && (
                      <pre className="noone-log-text max-h-60 overflow-auto rounded-sm bg-destructive/8 p-2 whitespace-pre-wrap wrap-anywhere leading-relaxed text-destructive">
                        {resp.stderr}
                      </pre>
                    )}
                    {resp && !resp.stdout && !resp.stderr && (
                      <div className="font-sans text-[11px] italic text-muted-foreground">
                        {t('term.no_output')}
                      </div>
                    )}
                    {resp?.truncated && (
                      <div className="font-sans text-[11px] text-status-warn">
                        {t('term.truncated')}
                      </div>
                    )}
                  </>
                )}
              </div>
            );
          })
        )}

        {running && (
          <div className="flex shrink-0 items-center gap-2 px-1 font-sans text-xs text-muted-foreground">
            <Spinner className="size-3.5" />
            <span>{t('term.running')}</span>
          </div>
        )}
      </div>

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
            disabled={running}
            placeholder={t('term.placeholder')}
            autoFocus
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
          disabled={running || !cmdInput.trim()}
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
