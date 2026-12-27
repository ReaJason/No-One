import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  Download01Icon,
  EraserIcon,
  FolderArchiveIcon,
  HelpCircleIcon,
  Search01Icon,
  SlidersHorizontalIcon,
  TextWrapIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { TerminalCodeOperation } from '@/components/terminal/CodeOperationsDialog';
import {
  formatBackendLabel,
  formatEncodingLabel,
  validateCommandTemplateInput,
  validateShellPathInput,
  type CommandTemplateValidation,
  type ShellPathValidation,
} from '@/components/terminal/terminalHelpers';
import {
  SHELL_DISPLAY,
  SHORTCUT_LEGEND,
  type TerminalEncoding,
  type TerminalShell,
} from '@/components/terminal/terminalTypes';
import type { BlockedCommandState } from '@/components/terminal/terminalUiReducer';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group';
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea, type ScrollSearchMatch } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { CmdExecBackend, SiteTerminalPreferences } from '@/types';

interface TerminalTopControlsProps {
  offlineCachedMode: boolean;
  isWindowsTarget: boolean;
  terminalMode: 'command' | 'pty';
  onTerminalModeChange: (mode: 'command' | 'pty') => void;
  presets: Array<{ label: string; cmd: string }>;
  running: boolean;
  entriesCount: number;
  outputFilter: string;
  onOutputFilterChange: (value: string) => void;
  hasFilter: boolean;
  filterInputRef: React.RefObject<HTMLInputElement | null>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  searchMatches: ScrollSearchMatch[];
  activeMatchIdx: number;
  onJumpToSearchMatch: (delta: 1 | -1) => void;
  opsecEnabled: boolean;
  opsecDisabling: boolean;
  blockedCommand: BlockedCommandState | null;
  onDisableOpsec: (resumePending: boolean) => void;
  optionsOpen: boolean;
  onOptionsOpenChange: (open: boolean) => void;
  helpOpen: boolean;
  onHelpOpenChange: (open: boolean) => void;
  shell: TerminalShell;
  onShellChange: (next: TerminalShell) => void;
  shellPath: string;
  onShellPathChange: (next: string, validation: ShellPathValidation) => void;
  onCommitShellPath: (next: string) => void;
  shellPathError: ShellPathValidation;
  shellPathErrorText: (validation: ShellPathValidation) => string;
  commandTemplate: string;
  onCommandTemplateChange: (next: string, validation: CommandTemplateValidation) => void;
  onCommitCommandTemplate: (next: string) => void;
  templateError: CommandTemplateValidation;
  templateErrorText: (validation: CommandTemplateValidation) => string;
  encoding: TerminalEncoding;
  onEncodingChange: (next: TerminalEncoding) => void;
  backend: CmdExecBackend;
  onBackendChange: (next: CmdExecBackend) => void;
  timeoutMs: number;
  onTimeoutMsChange: (next: number) => void;
  wrapLines: boolean;
  onToggleWrapLines: () => void;
  onResetOptions: () => void;
  onOpenCodeOperation: (op: TerminalCodeOperation) => void;
  onRunCommand: (cmd: string) => void;
  onFocusPromptAtEnd: (text?: string) => void;
  onClearScreen: () => void;
  onExportTranscript: () => void;
  onUpdatePreferences: (patch: SiteTerminalPreferences) => void;
  preservePromptFocusOnMouseDown: (e: React.MouseEvent<HTMLButtonElement>) => void;
  handleButtonMouseUp: (e: React.MouseEvent<HTMLButtonElement>, action: () => void) => void;
  handleButtonClick: (action: () => void) => void;
}

export const TerminalTopControls: React.FC<TerminalTopControlsProps> = ({
  offlineCachedMode,
  isWindowsTarget,
  terminalMode,
  onTerminalModeChange,
  presets,
  running,
  entriesCount,
  outputFilter,
  onOutputFilterChange,
  hasFilter,
  filterInputRef,
  inputRef,
  searchMatches,
  activeMatchIdx,
  onJumpToSearchMatch,
  opsecEnabled,
  opsecDisabling,
  blockedCommand,
  onDisableOpsec,
  optionsOpen,
  onOptionsOpenChange,
  helpOpen,
  onHelpOpenChange,
  shell,
  onShellChange,
  shellPath,
  onShellPathChange,
  onCommitShellPath,
  shellPathError,
  shellPathErrorText,
  commandTemplate,
  onCommandTemplateChange,
  onCommitCommandTemplate,
  templateError,
  templateErrorText,
  encoding,
  onEncodingChange,
  backend,
  onBackendChange,
  timeoutMs,
  onTimeoutMsChange,
  wrapLines,
  onToggleWrapLines,
  onResetOptions,
  onOpenCodeOperation,
  onRunCommand,
  onFocusPromptAtEnd,
  onClearScreen,
  onExportTranscript,
  onUpdatePreferences,
  preservePromptFocusOnMouseDown,
  handleButtonMouseUp,
  handleButtonClick,
}) => {
  const { t } = useI18n();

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

  return (
    <>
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
            onClick={() => onDisableOpsec(false)}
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
            onClick={() => onDisableOpsec(true)}
          >
            {opsecDisabling && <Spinner data-icon="inline-start" />}
            {t('opsec.disable_and_run_button')}
          </Button>
        </div>
      )}

      <div
        className="flex shrink-0 flex-wrap items-center justify-between gap-2"
        data-testid="terminal-top-controls"
      >
        {!offlineCachedMode && (
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <SegmentedControl
              size="sm"
              value={terminalMode}
              onValueChange={(v) => onTerminalModeChange(v === 'pty' ? 'pty' : 'command')}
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
                            onRunCommand(p.cmd);
                          } else {
                            onFocusPromptAtEnd(p.cmd);
                          }
                        })
                      }
                      onClick={(e) =>
                        handleButtonClick(() => {
                          if (e.shiftKey || e.metaKey || e.ctrlKey) {
                            onRunCommand(p.cmd);
                          } else {
                            onFocusPromptAtEnd(p.cmd);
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
                      onClick={() => onOpenCodeOperation('zip-compress')}
                    >
                      <HugeiconsIcon icon={FolderArchiveIcon} strokeWidth={2} />
                      {t('term.code_op_zip_compress')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      data-testid="terminal-code-op-zip-extract"
                      onClick={() => onOpenCodeOperation('zip-extract')}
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

        <div className="ml-auto flex flex-wrap items-center gap-2">
          {entriesCount > 0 && (
            <InputGroup size="sm" className={cn('bg-background', hasFilter ? 'w-64' : 'w-44')}>
              <InputGroupAddon align="inline-start">
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-4" />
              </InputGroupAddon>
              <InputGroupInput
                ref={filterInputRef}
                aria-label={t('term.filter_aria')}
                data-testid="terminal-filter-input"
                value={outputFilter}
                onChange={(e) => onOutputFilterChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') {
                    e.preventDefault();
                    onOutputFilterChange('');
                    inputRef.current?.focus({ preventScroll: true });
                  } else if (e.key === 'Enter' && hasFilter) {
                    e.preventDefault();
                    onJumpToSearchMatch(e.shiftKey ? -1 : 1);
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
                    onClick={() => onJumpToSearchMatch(-1)}
                  >
                    <HugeiconsIcon icon={ArrowUp01Icon} strokeWidth={2} className="size-4" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('term.filter_next_match')}
                    data-testid="terminal-filter-next"
                    disabled={searchMatches.length === 0}
                    onClick={() => onJumpToSearchMatch(1)}
                  >
                    <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} className="size-4" />
                  </InputGroupButton>
                  <InputGroupButton
                    size="icon-xs"
                    aria-label={t('term.filter_clear')}
                    data-testid="terminal-filter-clear"
                    onClick={() => {
                      onOutputFilterChange('');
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
            <Popover open={optionsOpen} onOpenChange={onOptionsOpenChange}>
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
                    <Button type="button" size="xs" variant="ghost" onClick={onResetOptions}>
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
                      onShellChange(nextShell);
                      onUpdatePreferences({ shell: nextShell });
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
                    onChange={(e) =>
                      onShellPathChange(e.target.value, validateShellPathInput(e.target.value))
                    }
                    onBlur={(e) => onCommitShellPath(e.target.value)}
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
                    onChange={(e) =>
                      onCommandTemplateChange(
                        e.target.value,
                        validateCommandTemplateInput(e.target.value)
                      )
                    }
                    onBlur={(e) => onCommitCommandTemplate(e.target.value)}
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
                      onEncodingChange(nextEncoding);
                      onUpdatePreferences({ encoding: nextEncoding });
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
                        onBackendChange(nextBackend);
                        onUpdatePreferences({ backend: nextBackend });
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
                      onTimeoutMsChange(nextTimeout);
                      onUpdatePreferences({ timeout_ms: nextTimeout });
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
              onClick={onToggleWrapLines}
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
                disabled={entriesCount === 0}
                onMouseDown={preservePromptFocusOnMouseDown}
                onMouseUp={(e) => handleButtonMouseUp(e, onClearScreen)}
                onClick={() => handleButtonClick(onClearScreen)}
              >
                <HugeiconsIcon icon={EraserIcon} strokeWidth={2} className="size-4" />
              </Button>
            </TooltipLabel>
          )}

          <Popover open={helpOpen} onOpenChange={onHelpOpenChange}>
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
              disabled={entriesCount === 0}
              onClick={onExportTranscript}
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
                disabled={entriesCount === 0}
                onClick={onExportTranscript}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} className="size-4" />
              </Button>
            </TooltipLabel>
          )}
        </div>
      </div>
    </>
  );
};
