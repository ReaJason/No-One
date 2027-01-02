import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  CommandLineIcon,
  Copy01Icon,
  PencilEdit01Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import {
  formatBackendLabel,
  formatEncodingLabel,
  resolveHistoryPromptUsername,
} from '@/components/terminal/terminalHelpers';
import {
  isPrivilegeRecoveryCode,
  type ActiveExecutionState,
  type TerminalTranscriptEntry,
} from '@/components/terminal/terminalTypes';
import { Button } from '@/components/ui/button';
import {
  ScrollArea,
  type ScrollLandmark,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { SitePrivilegeController } from '@/hooks/useSitePrivilege';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { extractSentencePreview } from '@/lib/scrollManager';
import type { CommandIdentity } from '@/types';

const MAX_TERMINAL_HIGHLIGHT_MARKS = 600;

interface TerminalTranscriptPaneProps {
  scrollRef: React.RefObject<HTMLDivElement | null>;
  currentScreenRef: React.RefObject<HTMLDivElement | null>;
  landmarks: ScrollLandmark[];
  searchMatches: ScrollSearchMatch[];
  historyLoading: boolean;
  entries: TerminalTranscriptEntry[];
  displayedEntries: TerminalTranscriptEntry[];
  effectiveClearAnchor: number;
  entriesBeforeClear: TerminalTranscriptEntry[];
  entriesAfterClear: TerminalTranscriptEntry[];
  screenViewportHeight: number;
  activeExecution: ActiveExecutionState | null;
  elapsedMs: number;
  offlineCachedMode: boolean;
  reconnecting: boolean;
  onReconnect?: () => void;
  hasFilter: boolean;
  outputFilter: string;
  onClearFilter: () => void;
  wrapLines: boolean;
  running: boolean;
  privilegeRetryEntryId: number | null;
  privilegeController: SitePrivilegeController;
  originalPromptUser: string;
  elevatedIdentityUser: string;
  onFocusPromptAtEnd: (nextText?: string) => void;
  onRunCommand: (cmd: string, identityOverride?: CommandIdentity) => void;
  onElevateAndRetry: (entry: TerminalTranscriptEntry) => void;
  preservePromptFocusOnMouseDown: (e: React.MouseEvent<HTMLButtonElement>) => void;
  handleButtonMouseUp: (e: React.MouseEvent<HTMLButtonElement>, action: () => void) => void;
  handleButtonClick: (action: () => void) => void;
}

export const TerminalTranscriptPane: React.FC<TerminalTranscriptPaneProps> = ({
  scrollRef,
  currentScreenRef,
  landmarks,
  searchMatches,
  historyLoading,
  entries,
  displayedEntries,
  effectiveClearAnchor,
  entriesBeforeClear,
  entriesAfterClear,
  screenViewportHeight,
  activeExecution,
  elapsedMs,
  offlineCachedMode,
  reconnecting,
  onReconnect,
  hasFilter,
  outputFilter,
  onClearFilter,
  wrapLines,
  running,
  privilegeRetryEntryId,
  privilegeController,
  originalPromptUser,
  elevatedIdentityUser,
  onFocusPromptAtEnd,
  onRunCommand,
  onElevateAndRetry,
  preservePromptFocusOnMouseDown,
  handleButtonMouseUp,
  handleButtonClick,
}) => {
  const { t } = useI18n();
  const outputWrapClass = wrapLines ? 'whitespace-pre-wrap wrap-anywhere' : 'whitespace-pre';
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

  function renderRecoveryActions(entry: TerminalTranscriptEntry) {
    if (!isPrivilegeRecoveryCode(entry.errorCode)) {
      return (
        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={running}
            onClick={() => onFocusPromptAtEnd(entry.cmd)}
          >
            {t('term.edit_command')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="secondary"
            disabled={running}
            onClick={() => onRunCommand(entry.cmd)}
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
          onClick={() => onElevateAndRetry(entry)}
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
            onRunCommand(entry.cmd, 'original');
          }}
        >
          {t('term.privilege_retry_original')}
        </Button>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          disabled={running}
          onClick={() => onFocusPromptAtEnd(entry.cmd)}
        >
          {t('term.edit_command')}
        </Button>
      </div>
    );
  }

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
                      onMouseUp={(e) => handleButtonMouseUp(e, () => onFocusPromptAtEnd(entry.cmd))}
                      onClick={() => handleButtonClick(() => onFocusPromptAtEnd(entry.cmd))}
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
                      onMouseUp={(e) => handleButtonMouseUp(e, () => onRunCommand(entry.cmd))}
                      onClick={() => handleButtonClick(() => onRunCommand(entry.cmd))}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
                    </button>
                  </TooltipLabel>
                </>
              )}
            </div>
          </div>
        </div>

        {entry.error ? (
          <div className="flex flex-col gap-1 font-sans text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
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
            {!entry.aborted && entry.errorInfo?.technicalDetail && (
              <ErrorDetailsDisclosure error={entry.errorInfo} />
            )}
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
                onClick: onClearFilter,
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
  );
};
