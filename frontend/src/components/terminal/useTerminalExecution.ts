import { useCallback, useEffect, useRef, useState } from 'react';

import { api, ApiError, classifyError, formatErrorHint, formatErrorMessage } from '@/api';
import type { CodeOperationCompletion } from '@/components/terminal/CodeOperationsDialog';
import {
  formatTranscriptExport,
  validateCommandTemplateInput,
  validateShellPathInput,
  type CommandTemplateValidation,
  type ShellPathValidation,
} from '@/components/terminal/terminalHelpers';
import {
  isPrivilegeRecoveryCode,
  type ActiveExecutionState,
  type TerminalEncoding,
  type TerminalShell,
  type TerminalTranscriptEntry,
} from '@/components/terminal/terminalTypes';
import type { BlockedCommandState } from '@/components/terminal/terminalUiReducer';
import { pushToast } from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { usePendingAction } from '@/hooks/usePendingAction';
import type { SitePrivilegeController } from '@/hooks/useSitePrivilege';
import { useI18n } from '@/lib/i18n';
import { notifyOpsecStatusChanged } from '@/lib/opsec';
import { saveFileWithPicker } from '@/lib/saveFile';
import type { CmdExecBackend, CommandIdentity, Site, SiteTerminalPreferences } from '@/types';

interface UseTerminalExecutionOptions {
  site: Site;
  offlineCachedMode: boolean;
  isActiveRef: React.RefObject<boolean>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  cwd: string;
  setCwd: React.Dispatch<React.SetStateAction<string>>;
  cmdInput: string;
  setCmdInput: React.Dispatch<React.SetStateAction<string>>;
  shell: TerminalShell;
  shellPath: string;
  commandTemplate: string;
  setShellPathError: React.Dispatch<React.SetStateAction<ShellPathValidation>>;
  setTemplateError: React.Dispatch<React.SetStateAction<CommandTemplateValidation>>;
  encoding: TerminalEncoding;
  backend: CmdExecBackend;
  timeoutMs: number;
  entries: TerminalTranscriptEntry[];
  setEntries: React.Dispatch<React.SetStateAction<TerminalTranscriptEntry[]>>;
  setHistory: React.Dispatch<React.SetStateAction<string[]>>;
  setHistoryIdx: React.Dispatch<React.SetStateAction<number>>;
  entryIdRef: React.RefObject<number>;
  draftBeforeHistoryRef: React.RefObject<string>;
  identity: CommandIdentity;
  promptUserForIdentity: (targetIdentity: CommandIdentity) => string;
  privilegeController: SitePrivilegeController;
  optionsOpen: boolean;
  helpOpen: boolean;
  blockedCommand: BlockedCommandState | null;
  onOpenOptions: () => void;
  onSetOpsecEnabled: (enabled: boolean) => void;
  onSetBlockedCommand: (blocked: BlockedCommandState | null) => void;
  onClearScreen: () => void;
  onUpdatePreferences: (patch: SiteTerminalPreferences) => void;
}

export function useTerminalExecution({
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
  backend,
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
  optionsOpen,
  helpOpen,
  blockedCommand,
  onOpenOptions,
  onSetOpsecEnabled,
  onSetBlockedCommand,
  onClearScreen,
  onUpdatePreferences,
}: UseTerminalExecutionOptions) {
  const { t, locale } = useI18n();
  const { pending: running, run: runCommandAction } = usePendingAction();
  const { pending: opsecDisabling, run: runDisableOpsecAction } = usePendingAction();
  const showRunSpinner = useDelayedLoading(running);

  const [privilegeRetryEntryId, setPrivilegeRetryEntryId] = useState<number | null>(null);
  const [activeExecution, setActiveExecution] = useState<ActiveExecutionState | null>(null);
  const [elapsedMs, setElapsedMs] = useState(0);
  const [liveAnnouncement, setLiveAnnouncement] = useState('');

  const execAbortRef = useRef<AbortController | null>(null);
  const runningRef = useRef(false);
  const wasRunningRef = useRef(false);

  useEffect(() => {
    setActiveExecution(null);
    setElapsedMs(0);
    setPrivilegeRetryEntryId(null);
  }, [site.id]);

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

  useEffect(() => {
    if (wasRunningRef.current && !running) {
      inputRef.current?.focus({ preventScroll: true });
    }
    wasRunningRef.current = running;
  }, [inputRef, running]);

  const handleAbortCommand = useCallback(() => {
    execAbortRef.current?.abort();
  }, []);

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

  const shellPathErrorText = useCallback(
    (validation: ShellPathValidation): string => {
      if (validation === 'not_absolute') return t('term.shell_path_requires_absolute');
      if (validation === 'control_character') return t('term.shell_path_invalid_character');
      if (validation === 'too_long') return t('term.shell_path_too_long');
      return '';
    },
    [t]
  );

  const templateErrorText = useCallback(
    (validation: CommandTemplateValidation): string => {
      if (validation === 'missing_placeholder')
        return t('term.command_template_requires_placeholder');
      if (validation === 'too_long') return t('term.command_template_too_long');
      return '';
    },
    [t]
  );

  const runCommand = useCallback(
    async (rawCmd?: string, identityOverride?: CommandIdentity) => {
      if (offlineCachedMode) return;
      const cmd = (rawCmd !== undefined ? rawCmd : cmdInput).trim();
      if (!cmd || runningRef.current) return;
      const requestIdentity = identityOverride ?? identity;

      if (cmd === 'clear' || cmd === 'cls') {
        setCmdInput('');
        draftBeforeHistoryRef.current = '';
        onClearScreen();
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
          onOpenOptions();
          const msg =
            nextShellErr !== 'ok'
              ? shellPathErrorText(nextShellErr)
              : templateErrorText(nextTplErr);
          if (msg) pushToast(msg, 'error', 4500);
          return;
        }
      }

      const cwdBefore = cwd;
      setCmdInput('');
      draftBeforeHistoryRef.current = '';
      setHistory((prev) => (prev[prev.length - 1] === cmd ? prev : [...prev.slice(-99), cmd]));
      setHistoryIdx(-1);
      onSetBlockedCommand(null);
      runningRef.current = true;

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

      await runCommandAction(async () => {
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
            onUpdatePreferences({ cwd: resp.cwd });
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
          const errorInfo = wasAborted
            ? undefined
            : classifyError(err, locale, { context: 'terminal' });
          if (errorCode === 'opsec_blocked') {
            onSetBlockedCommand({ cmd, identity: requestIdentity });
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
                  : formatErrorMessage(errorInfo!, locale, { includeDetail: true }),
              errorCode,
              errorInfo,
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
          setActiveExecution(null);
        }
      });
    },
    [
      backend,
      cmdInput,
      commandTemplate,
      cwd,
      draftBeforeHistoryRef,
      encoding,
      entryIdRef,
      identity,
      offlineCachedMode,
      onClearScreen,
      onOpenOptions,
      onSetBlockedCommand,
      onUpdatePreferences,
      privilegeController,
      promptUserForIdentity,
      runCommandAction,
      setCmdInput,
      setCwd,
      setEntries,
      setHistory,
      setHistoryIdx,
      setShellPathError,
      setTemplateError,
      shell,
      shellPath,
      shellPathErrorText,
      site.id,
      locale,
      t,
      templateErrorText,
      timeoutMs,
    ]
  );

  const disableOpsec = useCallback(
    async (resumePending: boolean): Promise<boolean> => {
      if (opsecDisabling) return false;
      const pending = resumePending ? blockedCommand : null;
      let disabled = false;
      await runDisableOpsecAction(async () => {
        try {
          const status = await api.setOpsecEnabled(false);
          onSetOpsecEnabled(status.enabled);
          notifyOpsecStatusChanged(status.enabled);
          pushToast(t('opsec.disabled_toast'), 'success');
          if (pending) {
            onSetBlockedCommand(null);
            void runCommand(pending.cmd, pending.identity);
          } else {
            onSetBlockedCommand(null);
          }
          disabled = !status.enabled;
        } catch (err) {
          pushToast(formatErrorHint(err), 'error', 4500);
          disabled = false;
        }
      });
      return disabled;
    },
    [
      blockedCommand,
      onSetBlockedCommand,
      onSetOpsecEnabled,
      opsecDisabling,
      runCommand,
      runDisableOpsecAction,
      t,
    ]
  );

  const handleCodeOperationCompleted = useCallback(
    (completion: CodeOperationCompletion) => {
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
    },
    [cwd, entryIdRef, setEntries, t]
  );

  const handleElevateAndRetry = useCallback(
    async (entry: TerminalTranscriptEntry) => {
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
    },
    [privilegeController, runCommand, t]
  );

  const handleExportTranscript = useCallback(async () => {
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
  }, [entries, site.name, t]);

  return {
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
  };
}
