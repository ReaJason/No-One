import React, {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
} from 'react';

import { api } from '@/api';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { TerminalWireframe } from '@/components/empty/EmptyWireframes';
import { PrivilegeBar } from '@/components/PrivilegeBar';
import { CodeOperationsDialog } from '@/components/terminal/CodeOperationsDialog';
import { PtyTerminalPane } from '@/components/terminal/PtyTerminalPane';
import { TerminalCommandCard } from '@/components/terminal/TerminalCommandCard';
import {
  formatTerminalPromptContext,
  getSupportedCmdExecBackends,
  isCursorOnFirstLine,
  isCursorOnLastLine,
  resolveCommandIdentity,
  stepHistoryDown,
  stepHistoryUp,
} from '@/components/terminal/terminalHelpers';
import { TerminalTopControls } from '@/components/terminal/TerminalTopControls';
import { TerminalTranscriptPane } from '@/components/terminal/TerminalTranscriptPane';
import {
  COMMON_POSIX_PRESETS,
  COMMON_WINDOWS_PRESETS,
  createInitialTerminalSession,
  ORPHAN_UP_DEDUPE_MS,
  RUNTIME_PRESETS,
  type TerminalEncoding,
  type TerminalSessionState,
  type TerminalShell,
  type TerminalTranscriptEntry,
} from '@/components/terminal/terminalTypes';
import {
  createInitialTerminalUiState,
  terminalUiReducer,
} from '@/components/terminal/terminalUiReducer';
import { useTerminalExecution } from '@/components/terminal/useTerminalExecution';
import { useTerminalSessionState } from '@/components/terminal/useTerminalSessionState';
import {
  collectDomSearchMatches,
  scrollElementIntoViewport,
  type ScrollLandmark,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { useSitePrivilege } from '@/hooks/useSitePrivilege';
import { useOnTabActiveChange, useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import { OPSEC_STATUS_CHANGED_EVENT } from '@/lib/opsec';
import { getEffectiveCssZoom } from '@/lib/scrollManager';
import type { CommandIdentity, Site, SiteTerminalPreferences } from '@/types';

export { createInitialTerminalSession };
export type { TerminalEncoding, TerminalSessionState, TerminalShell, TerminalTranscriptEntry };

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteTerminalPreferences;
  onUpdatePreferences?: (patch: SiteTerminalPreferences) => void;
  defaultCwd?: string;
  initialCwdTarget?: { cwd: string; nonce: number } | null;
  osFamily?: string;
  username?: string;
  runtimeCharset?: string;
  isDotNetFramework?: boolean;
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

export const TerminalView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  defaultCwd = '',
  initialCwdTarget = null,
  osFamily = '',
  username = '',
  runtimeCharset = '',
  isDotNetFramework = false,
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
  const normalizedOsFamily = osFamily.trim().toLowerCase();
  const isWindowsTarget = normalizedOsFamily === 'windows';
  const isKnownNonWindows = normalizedOsFamily !== '' && !isWindowsTarget;
  const privilegeEnabled =
    !offlineCachedMode &&
    !site.archived_at &&
    (site.runtime === 'dotnet' || site.runtime === 'java') &&
    !isKnownNonWindows;
  const privilegeController = useSitePrivilege(site.id, privilegeEnabled);
  const showPrivilegeBar = privilegeEnabled && privilegeController.view?.status !== 'unsupported';
  const ptyHostTrack = site.capabilities?.capabilities?.host_track || '';
  const ptyStreamCapable = useMemo(() => {
    if (site.runtime === 'php' || site.runtime === 'asp') return false;
    const caps = site.capabilities?.capabilities;
    if (!caps) {
      if (site.runtime === 'dotnet' && /\.(?:aspx|asmx)(?:[?#]|$)/i.test(site.endpoint || '')) {
        return false;
      }
      return true;
    }
    if (!caps.memory_resident) return false;
    if (!caps.websocket_upgrade && !caps.http2_trailers && !caps.chunked_streaming) return false;
    return true;
  }, [site.runtime, site.capabilities, site.endpoint]);

  const supportedBackends = useMemo(
    () => getSupportedCmdExecBackends(site.runtime),
    [site.runtime]
  );

  const [ui, dispatchUi] = useReducer(
    terminalUiReducer,
    preferences?.wrap_lines ?? false,
    createInitialTerminalUiState
  );

  const [screenViewportHeight, setScreenViewportHeight] = useState(320);
  const [landmarks, setLandmarks] = useState<ScrollLandmark[]>([]);
  const [searchMatches, setSearchMatches] = useState<ScrollSearchMatch[]>([]);

  const windowMouseDownRef = useRef(false);
  const lastOrphanUpAtRef = useRef(0);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const currentScreenRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const filterInputRef = useRef<HTMLInputElement | null>(null);
  const cwdInputRef = useRef<HTMLInputElement | null>(null);
  const lastClearNonceRef = useRef(0);

  useEffect(() => {
    let active = true;
    api
      .getOpsecStatus()
      .then((status) => {
        if (active) dispatchUi({ type: 'SET_OPSEC_ENABLED', enabled: status.enabled });
      })
      .catch(() => {
        // Default to enabled when the setting cannot be read.
      });
    const onStatusChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ enabled?: boolean }>).detail;
      if (typeof detail?.enabled === 'boolean') {
        dispatchUi({ type: 'SET_OPSEC_ENABLED', enabled: detail.enabled });
      }
    };
    window.addEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
    return () => {
      active = false;
      window.removeEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
    };
  }, []);

  const handleResetForSite = useCallback((wrapLines: boolean) => {
    dispatchUi({ type: 'RESET_FOR_SITE', wrapLines });
  }, []);

  const handleStopEditCwd = useCallback(() => {
    dispatchUi({ type: 'STOP_EDIT_CWD' });
  }, []);

  const handleWrapLinesSynced = useCallback((wrapLines: boolean) => {
    dispatchUi({ type: 'SET_WRAP_LINES', wrap: wrapLines });
  }, []);

  const handleOpenOptions = useCallback(() => {
    dispatchUi({ type: 'SET_OPTIONS_OPEN', open: true });
  }, []);

  const handleSetOpsecEnabled = useCallback((enabled: boolean) => {
    dispatchUi({ type: 'SET_OPSEC_ENABLED', enabled });
  }, []);

  const handleSetBlockedCommand = useCallback(
    (blocked: { cmd: string; identity: CommandIdentity } | null) => {
      dispatchUi({ type: 'SET_BLOCKED_COMMAND', blocked });
    },
    []
  );

  const {
    cwd,
    setCwd,
    cmdInput,
    setCmdInput,
    outputFilter,
    setOutputFilter,
    shell,
    setShell,
    shellPath,
    setShellPath,
    commandTemplate,
    setCommandTemplate,
    shellPathError,
    setShellPathError,
    templateError,
    setTemplateError,
    encoding,
    setEncoding,
    backend,
    setBackend,
    timeoutMs,
    setTimeoutMs,
    entries,
    setEntries,
    clearAnchorIndex,
    setClearAnchorIndex,
    clearNonce,
    setClearNonce,
    historyLoading,
    history,
    setHistory,
    historyIdx,
    setHistoryIdx,
    entryIdRef,
    draftBeforeHistoryRef,
    handleCommitCwdEdit,
    commitShellPath,
    commitCommandTemplate,
    resetOptionsToDefaults,
    updatePreferences,
  } = useTerminalSessionState({
    site,
    offlineCachedMode,
    preferences,
    onUpdatePreferences,
    defaultCwd,
    initialCwdTarget,
    session,
    onSessionChange,
    inputRef,
    onResetForSite: handleResetForSite,
    onStopEditCwd: handleStopEditCwd,
    onWrapLinesSynced: handleWrapLinesSynced,
  });

  const identity = resolveCommandIdentity(
    privilegeEnabled,
    privilegeController.view,
    privilegeController.preferences
  );

  const elevatedActive = privilegeController.view?.status === 'elevated';
  const interactiveIdentity =
    privilegeEnabled && privilegeController.view?.status !== 'unsupported';
  const originalPromptUser = username.trim();
  const elevatedIdentityUser = privilegeController.view?.identity?.trim() || '';
  const elevatedPromptUser = elevatedIdentityUser || t('priv.command_elevated');

  const promptUserForIdentity = useCallback(
    (targetIdentity: CommandIdentity): string => {
      if (targetIdentity === 'elevated' && elevatedActive) {
        return elevatedPromptUser;
      }
      return originalPromptUser || (interactiveIdentity ? t('priv.command_original') : '');
    },
    [elevatedActive, elevatedPromptUser, interactiveIdentity, originalPromptUser, t]
  );

  const measureScreenHeight = useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const nextHeight = Math.max(160, el.clientHeight);
    setScreenViewportHeight((prev) => (prev === nextHeight ? prev : nextHeight));
  }, []);

  const handleClearScreen = useCallback(() => {
    if (entries.length === 0) return;
    setOutputFilter('');
    measureScreenHeight();
    setClearAnchorIndex(entries.length);
    setClearNonce((n) => n + 1);
  }, [entries.length, measureScreenHeight, setClearAnchorIndex, setClearNonce, setOutputFilter]);

  const effectiveBackend = supportedBackends.includes(backend) ? backend : 'auto';

  const {
    running,
    showRunSpinner,
    opsecDisabling,
    privilegeRetryEntryId,
    activeExecution,
    elapsedMs,
    liveAnnouncement,
    shellPathErrorText,
    templateErrorText,
    runCommand,
    disableOpsec,
    handleAbortCommand,
    handleCodeOperationCompleted,
    handleElevateAndRetry,
    handleExportTranscript,
  } = useTerminalExecution({
    site,
    offlineCachedMode,
    isActiveRef,
    inputRef,
    cwd,
    setCwd,
    cmdInput,
    setCmdInput,
    shell,
    shellPath,
    commandTemplate,
    setShellPathError,
    setTemplateError,
    encoding,
    backend: effectiveBackend,
    timeoutMs,
    entries,
    setEntries,
    setHistory,
    setHistoryIdx,
    entryIdRef,
    draftBeforeHistoryRef,
    identity,
    promptUserForIdentity,
    privilegeController,
    optionsOpen: ui.optionsOpen,
    helpOpen: ui.helpOpen,
    blockedCommand: ui.blockedCommand,
    onOpenOptions: handleOpenOptions,
    onSetOpsecEnabled: handleSetOpsecEnabled,
    onSetBlockedCommand: handleSetBlockedCommand,
    onClearScreen: handleClearScreen,
    onUpdatePreferences: updatePreferences,
  });

  useLayoutEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 128)}px`;
  }, [cmdInput]);

  useEffect(() => {
    if (ui.editingCwd) {
      cwdInputRef.current?.focus();
      cwdInputRef.current?.select();
    }
  }, [ui.editingCwd]);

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

  useOnTabActiveChange('terminal', (active) => {
    if (!active || offlineCachedMode || site.archived_at || site.runtime === 'asp') return;
    window.requestAnimationFrame(() => {
      inputRef.current?.focus({ preventScroll: true });
    });
  });

  const presets = useMemo(() => {
    const runtimePresets = (RUNTIME_PRESETS[site.runtime] || []).filter((preset) => {
      if (site.runtime === 'dotnet' && isDotNetFramework && preset.cmd === 'dotnet --info') {
        return false;
      }
      return true;
    });
    return [
      ...(isWindowsTarget ? COMMON_WINDOWS_PRESETS : COMMON_POSIX_PRESETS),
      ...runtimePresets,
    ].map((preset) => ({
      label: preset.labelKey ? t(preset.labelKey) : preset.label || preset.cmd,
      cmd: preset.cmd,
    }));
  }, [isDotNetFramework, isWindowsTarget, site.runtime, t]);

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

  const promptUsername = promptUserForIdentity(identity);
  const promptContext = formatTerminalPromptContext(promptUsername, cwd);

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

      <TerminalTopControls
        runtime={site.runtime}
        offlineCachedMode={offlineCachedMode}
        isWindowsTarget={isWindowsTarget}
        terminalMode={ui.terminalMode}
        onTerminalModeChange={(mode) => dispatchUi({ type: 'SET_TERMINAL_MODE', mode })}
        presets={presets}
        running={running}
        entriesCount={entries.length}
        outputFilter={outputFilter}
        onOutputFilterChange={setOutputFilter}
        hasFilter={hasFilter}
        filterInputRef={filterInputRef}
        inputRef={inputRef}
        searchMatches={searchMatches}
        activeMatchIdx={activeMatchIdx}
        onJumpToSearchMatch={jumpToSearchMatch}
        opsecEnabled={ui.opsecEnabled}
        opsecDisabling={opsecDisabling}
        blockedCommand={ui.blockedCommand}
        onDisableOpsec={(resumePending) => void disableOpsec(resumePending)}
        optionsOpen={ui.optionsOpen}
        onOptionsOpenChange={(open) => dispatchUi({ type: 'SET_OPTIONS_OPEN', open })}
        helpOpen={ui.helpOpen}
        onHelpOpenChange={(open) => dispatchUi({ type: 'SET_HELP_OPEN', open })}
        shell={shell}
        onShellChange={setShell}
        shellPath={shellPath}
        onShellPathChange={(next, validation) => {
          setShellPath(next);
          setShellPathError(validation);
        }}
        onCommitShellPath={commitShellPath}
        shellPathError={shellPathError}
        shellPathErrorText={shellPathErrorText}
        commandTemplate={commandTemplate}
        onCommandTemplateChange={(next, validation) => {
          setCommandTemplate(next);
          setTemplateError(validation);
        }}
        onCommitCommandTemplate={commitCommandTemplate}
        templateError={templateError}
        templateErrorText={templateErrorText}
        encoding={encoding}
        onEncodingChange={setEncoding}
        backend={effectiveBackend}
        onBackendChange={setBackend}
        timeoutMs={timeoutMs}
        onTimeoutMsChange={setTimeoutMs}
        wrapLines={ui.wrapLines}
        onToggleWrapLines={() => {
          const next = !ui.wrapLines;
          dispatchUi({ type: 'SET_WRAP_LINES', wrap: next });
          updatePreferences({ wrap_lines: next });
        }}
        onResetOptions={resetOptionsToDefaults}
        onOpenCodeOperation={(operation) => dispatchUi({ type: 'SET_CODE_OPERATION', operation })}
        onRunCommand={(cmd) => void runCommand(cmd)}
        onFocusPromptAtEnd={focusPromptAtEnd}
        onClearScreen={handleClearScreen}
        onExportTranscript={() => void handleExportTranscript()}
        onUpdatePreferences={updatePreferences}
        preservePromptFocusOnMouseDown={preservePromptFocusOnMouseDown}
        handleButtonMouseUp={handleButtonMouseUp}
        handleButtonClick={handleButtonClick}
      />

      {ui.terminalMode === 'pty' ? (
        <div className="flex min-h-0 flex-1 flex-col gap-2">
          {showPrivilegeBar && <PrivilegeBar controller={privilegeController} embedded />}
          <PtyTerminalPane
            siteId={site.id}
            shell={shell}
            cwd={cwd}
            encoding={encoding}
            runtimeCharset={runtimeCharset}
            disabled={offlineCachedMode || Boolean(site.archived_at)}
            opsecEnabled={ui.opsecEnabled}
            opsecDisabling={opsecDisabling}
            onDisableOpsec={() => disableOpsec(false)}
            onSwitchToCommandMode={() => dispatchUi({ type: 'SET_TERMINAL_MODE', mode: 'command' })}
            siteRuntime={site.runtime}
            hostTrack={ptyHostTrack}
            streamCapable={ptyStreamCapable}
          />
        </div>
      ) : (
        <>
          <TerminalTranscriptPane
            scrollRef={scrollRef}
            currentScreenRef={currentScreenRef}
            landmarks={landmarks}
            searchMatches={searchMatches}
            historyLoading={historyLoading}
            entries={entries}
            displayedEntries={displayedEntries}
            effectiveClearAnchor={effectiveClearAnchor}
            entriesBeforeClear={entriesBeforeClear}
            entriesAfterClear={entriesAfterClear}
            screenViewportHeight={screenViewportHeight}
            activeExecution={activeExecution}
            elapsedMs={elapsedMs}
            offlineCachedMode={offlineCachedMode}
            reconnecting={reconnecting}
            onReconnect={onReconnect}
            hasFilter={hasFilter}
            outputFilter={outputFilter}
            onClearFilter={() => setOutputFilter('')}
            wrapLines={ui.wrapLines}
            running={running}
            privilegeRetryEntryId={privilegeRetryEntryId}
            privilegeController={privilegeController}
            originalPromptUser={originalPromptUser}
            elevatedIdentityUser={elevatedIdentityUser}
            onFocusPromptAtEnd={focusPromptAtEnd}
            onRunCommand={(cmd, identityOverride) => void runCommand(cmd, identityOverride)}
            onElevateAndRetry={(entry) => void handleElevateAndRetry(entry)}
            preservePromptFocusOnMouseDown={preservePromptFocusOnMouseDown}
            handleButtonMouseUp={handleButtonMouseUp}
            handleButtonClick={handleButtonClick}
          />

          <TerminalCommandCard
            privilegeEnabled={privilegeEnabled}
            privilegeController={privilegeController}
            interactiveIdentity={interactiveIdentity}
            username={username}
            identity={identity}
            promptUsername={promptUsername}
            promptContext={promptContext}
            cwd={cwd}
            defaultCwd={defaultCwd}
            editingCwd={ui.editingCwd}
            cwdDraft={ui.cwdDraft}
            cwdInputRef={cwdInputRef}
            inputRef={inputRef}
            offlineCachedMode={offlineCachedMode}
            entriesCount={entries.length}
            cmdInput={cmdInput}
            running={running}
            showRunSpinner={showRunSpinner}
            onStartEditCwd={() => dispatchUi({ type: 'START_EDIT_CWD', draft: cwd })}
            onCwdDraftChange={(draft) => dispatchUi({ type: 'SET_CWD_DRAFT', draft })}
            onCommitCwdEdit={() => handleCommitCwdEdit(ui.cwdDraft)}
            onCancelEditCwd={() => dispatchUi({ type: 'STOP_EDIT_CWD' })}
            onResetCwdDefault={() => {
              setCwd(defaultCwd);
              updatePreferences({ cwd: '' });
              focusPromptAtEnd();
            }}
            onOpenPathInFiles={onOpenPathInFiles}
            onFocusPromptAtEnd={focusPromptAtEnd}
            onCmdInputChange={setCmdInput}
            onInputKeyDown={handleKeyDown}
            onRunCommand={() => void runCommand()}
            onAbortCommand={handleAbortCommand}
            preservePromptFocusOnMouseDown={preservePromptFocusOnMouseDown}
            handleButtonMouseUp={handleButtonMouseUp}
            handleButtonClick={handleButtonClick}
          />
        </>
      )}

      <CodeOperationsDialog
        site={site}
        cwd={cwd}
        operation={ui.codeOperation}
        onOpenChange={(open) => {
          if (!open) dispatchUi({ type: 'SET_CODE_OPERATION', operation: null });
        }}
        onCompleted={handleCodeOperationCompleted}
      />
    </div>
  );
};
