import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  Cancel01Icon,
  Copy01Icon,
  Database01Icon,
  Folder01Icon,
  FolderOpenIcon,
  PencilEdit01Icon,
  PlayIcon,
  RefreshIcon,
  StopIcon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { PrivilegeBar } from '@/components/PrivilegeBar';
import { TerminalIdentitySelector } from '@/components/TerminalIdentitySelector';
import { ABORT_SHORTCUT } from '@/components/terminal/terminalTypes';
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
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { SitePrivilegeController } from '@/hooks/useSitePrivilege';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type { CommandIdentity } from '@/types';

interface TerminalCommandCardProps {
  privilegeEnabled: boolean;
  privilegeController: SitePrivilegeController;
  interactiveIdentity: boolean;
  username: string;
  identity: CommandIdentity;
  promptUsername: string;
  promptContext: string;
  cwd: string;
  defaultCwd: string;
  editingCwd: boolean;
  cwdDraft: string;
  cwdInputRef: React.RefObject<HTMLInputElement | null>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  offlineCachedMode: boolean;
  entriesCount: number;
  cmdInput: string;
  running: boolean;
  showRunSpinner: boolean;
  onStartEditCwd: () => void;
  onCwdDraftChange: (value: string) => void;
  onCommitCwdEdit: () => void;
  onCancelEditCwd: () => void;
  onResetCwdDefault: () => void;
  onOpenPathInFiles?: (path: string) => void;
  onFocusPromptAtEnd: (nextText?: string) => void;
  onCmdInputChange: (value: string) => void;
  onInputKeyDown: (e: React.KeyboardEvent<HTMLTextAreaElement>) => void;
  onRunCommand: () => void;
  onAbortCommand: () => void;
  preservePromptFocusOnMouseDown: (e: React.MouseEvent<HTMLButtonElement>) => void;
  handleButtonMouseUp: (e: React.MouseEvent<HTMLButtonElement>, action: () => void) => void;
  handleButtonClick: (action: () => void) => void;
}

export const TerminalCommandCard: React.FC<TerminalCommandCardProps> = ({
  privilegeEnabled,
  privilegeController,
  interactiveIdentity,
  username,
  identity,
  promptUsername,
  promptContext,
  cwd,
  defaultCwd,
  editingCwd,
  cwdDraft,
  cwdInputRef,
  inputRef,
  offlineCachedMode,
  entriesCount,
  cmdInput,
  running,
  showRunSpinner,
  onStartEditCwd,
  onCwdDraftChange,
  onCommitCwdEdit,
  onCancelEditCwd,
  onResetCwdDefault,
  onOpenPathInFiles,
  onFocusPromptAtEnd,
  onCmdInputChange,
  onInputKeyDown,
  onRunCommand,
  onAbortCommand,
  preservePromptFocusOnMouseDown,
  handleButtonMouseUp,
  handleButtonClick,
}) => {
  const { t } = useI18n();
  const cwdLabel = cwd.trim() || '~';

  return (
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
                  onCommitCwdEdit();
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
                    onChange={(e) => onCwdDraftChange(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        onCancelEditCwd();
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
                      onClick={onCancelEditCwd}
                    >
                      <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
                    </InputGroupButton>
                  </InputGroupAddon>
                </InputGroup>
              </form>
            ) : offlineCachedMode && !cwd ? (
              <span className="inline-flex h-6 max-w-64 items-center gap-1 rounded-sm px-1 font-mono text-2xs">
                <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} className="size-4 shrink-0" />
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
                    <DropdownMenuItem data-testid="terminal-cwd-edit" onClick={onStartEditCwd}>
                      <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} className="size-4" />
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
                        onFocusPromptAtEnd();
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
                      <HugeiconsIcon icon={FolderOpenIcon} strokeWidth={2} className="size-4" />
                      {t('term.open_cwd_in_files')}
                    </DropdownMenuItem>
                  )}
                  {!offlineCachedMode && defaultCwd && cwd !== defaultCwd && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        data-testid="terminal-cwd-reset"
                        onClick={onResetCwdDefault}
                      >
                        <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                        {t('term.cwd_reset_default')}
                      </DropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>

          {offlineCachedMode && entriesCount > 0 && (
            <span
              data-testid="terminal-cached-notice"
              className="ml-1 inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-status-warn/30 bg-status-warn/8 px-2 font-sans text-2xs font-medium text-status-warn"
            >
              <HugeiconsIcon icon={Database01Icon} strokeWidth={2} className="size-4" />
              <span className="tabular-nums">
                {t('term.cached_inline_count', { count: entriesCount })}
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
          handleButtonClick(onRunCommand);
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
            onChange={(e) => onCmdInputChange(e.target.value)}
            onKeyDown={onInputKeyDown}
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
            onClick={onAbortCommand}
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
          onMouseUp={(e) => handleButtonMouseUp(e, onRunCommand)}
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
