import { useCallback, useEffect, useRef, useState } from 'react';

import { api } from '@/api';
import {
  validateCommandTemplateInput,
  validateShellPathInput,
  type CommandTemplateValidation,
  type ShellPathValidation,
} from '@/components/terminal/terminalHelpers';
import {
  mapHistoryEntries,
  type TerminalEncoding,
  type TerminalSessionState,
  type TerminalShell,
  type TerminalTranscriptEntry,
} from '@/components/terminal/terminalTypes';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type { CmdExecBackend, Site, SiteTerminalPreferences } from '@/types';

interface UseTerminalSessionStateOptions {
  site: Site;
  offlineCachedMode: boolean;
  preferences?: SiteTerminalPreferences;
  onUpdatePreferences?: (patch: SiteTerminalPreferences) => void;
  defaultCwd: string;
  initialCwdTarget?: { cwd: string; nonce: number } | null;
  session?: TerminalSessionState;
  onSessionChange?: (next: TerminalSessionState) => void;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  onResetForSite: (wrapLines: boolean) => void;
  onStopEditCwd: () => void;
  onWrapLinesSynced: (wrapLines: boolean) => void;
}

export function useTerminalSessionState({
  site,
  offlineCachedMode,
  preferences,
  onUpdatePreferences,
  defaultCwd,
  initialCwdTarget = null,
  session,
  onSessionChange,
  inputRef,
  onResetForSite,
  onStopEditCwd,
  onWrapLinesSynced,
}: UseTerminalSessionStateOptions) {
  const { t } = useI18n();

  const [cwd, setCwd] = useState(
    () => initialCwdTarget?.cwd || session?.cwd || preferences?.cwd || defaultCwd
  );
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
  const [entries, setEntries] = useState<TerminalTranscriptEntry[]>(() => session?.entries || []);
  const [clearAnchorIndex, setClearAnchorIndex] = useState<number>(
    () => session?.clearAnchorIndex || 0
  );
  const [clearNonce, setClearNonce] = useState(0);
  const [loadedSiteId, setLoadedSiteId] = useState<string | undefined>(() => session?.loadedSiteId);
  const [historyLoading, setHistoryLoading] = useState(
    () =>
      (!site.archived_at || offlineCachedMode) &&
      site.runtime !== 'asp' &&
      session?.loadedSiteId !== site.id
  );
  const [history, setHistory] = useState<string[]>(() => session?.history || []);
  const [historyIdx, setHistoryIdx] = useState<number>(-1);

  const entryIdRef = useRef(session?.nextEntryId || 1);
  const draftBeforeHistoryRef = useRef('');
  const prevSiteIdRef = useRef(site.id);
  const preferencesRef = useRef(preferences);
  preferencesRef.current = preferences;
  const onUpdatePreferencesRef = useRef(onUpdatePreferences);
  onUpdatePreferencesRef.current = onUpdatePreferences;
  const onSessionChangeRef = useRef(onSessionChange);
  onSessionChangeRef.current = onSessionChange;
  const lastCwdTargetNonceRef = useRef<number | null>(null);
  const pendingTargetCwdRef = useRef<string | null>(initialCwdTarget?.cwd ?? null);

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
    setShell(nextPrefs?.shell ?? 'auto');
    setShellPath(nextPrefs?.shell_path ?? '');
    setCommandTemplate(nextPrefs?.command_template ?? '');
    setShellPathError('ok');
    setTemplateError('ok');
    setEncoding(nextPrefs?.encoding ?? 'auto');
    setBackend(nextPrefs?.backend ?? 'auto');
    setTimeoutMs(nextPrefs?.timeout_ms ?? 10000);
    onResetForSite(nextPrefs?.wrap_lines ?? false);
    entryIdRef.current = 1;
  }, [site.id, defaultCwd, onResetForSite]);

  useEffect(() => {
    if (preferences?.shell !== undefined) setShell(preferences.shell);
  }, [preferences?.shell]);

  useEffect(() => {
    if (preferences?.shell_path !== undefined) setShellPath(preferences.shell_path);
  }, [preferences?.shell_path]);

  useEffect(() => {
    if (preferences?.command_template !== undefined) {
      setCommandTemplate(preferences.command_template);
    }
  }, [preferences?.command_template]);

  useEffect(() => {
    if (preferences?.encoding !== undefined) setEncoding(preferences.encoding);
  }, [preferences?.encoding]);

  useEffect(() => {
    if (preferences?.backend !== undefined) setBackend(preferences.backend);
  }, [preferences?.backend]);

  useEffect(() => {
    if (preferences?.timeout_ms !== undefined) setTimeoutMs(preferences.timeout_ms);
  }, [preferences?.timeout_ms]);

  useEffect(() => {
    if (preferences?.wrap_lines !== undefined) {
      onWrapLinesSynced(preferences.wrap_lines);
    }
  }, [onWrapLinesSynced, preferences?.wrap_lines]);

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
    onStopEditCwd();
    onUpdatePreferencesRef.current?.({ cwd: initialCwdTarget.cwd });
    window.setTimeout(() => {
      inputRef.current?.focus();
    }, 0);
  }, [initialCwdTarget, inputRef, onStopEditCwd]);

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

  const handleCommitCwdEdit = useCallback(
    (cwdDraft: string) => {
      const trimmed = cwdDraft.trim();
      onStopEditCwd();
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
    },
    [cwd, defaultCwd, onStopEditCwd, t]
  );

  const commitShellPath = useCallback((next: string) => {
    setShellPath(next);
    const validation = validateShellPathInput(next);
    setShellPathError(validation);
    if (validation !== 'ok') return;
    const trimmed = next.trim();
    if (trimmed === (preferencesRef.current?.shell_path ?? '')) return;
    onUpdatePreferencesRef.current?.({ shell_path: trimmed });
  }, []);

  const commitCommandTemplate = useCallback((next: string) => {
    setCommandTemplate(next);
    const validation = validateCommandTemplateInput(next);
    setTemplateError(validation);
    if (validation !== 'ok') return;
    const trimmed = next.trim();
    if (trimmed === (preferencesRef.current?.command_template ?? '')) return;
    onUpdatePreferencesRef.current?.({ command_template: trimmed });
  }, []);

  const resetOptionsToDefaults = useCallback(() => {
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
  }, []);

  const updatePreferences = useCallback((patch: SiteTerminalPreferences) => {
    onUpdatePreferencesRef.current?.(patch);
  }, []);

  return {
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
  };
}
