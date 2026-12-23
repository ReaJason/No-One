import { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowUpRight01Icon, Download01Icon, RefreshIcon } from '@hugeicons/core-free-icons';

import { classifyError, formatErrorMessage } from '@/api';
import { ReleaseNotesMarkdown } from '@/components/ReleaseNotesMarkdown';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { restartAppUpdate, startAppUpdateDownload, useAppUpdate } from '@/lib/appUpdateStore';
import { useI18n } from '@/lib/i18n';
import { formatDisplayVersion } from '@/lib/releaseNotesMarkdown';

interface Props {
  currentVersion?: string;
  beforeRestart?: () => Promise<void>;
}

export function UpdateHeaderButton({ currentVersion, beforeRestart }: Props) {
  const { t, locale } = useI18n();
  const update = useAppUpdate();
  const [open, setOpen] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [startingDownload, setStartingDownload] = useState(false);
  const [actionError, setActionError] = useState('');

  const isDownloadingPhase =
    update.phase === 'downloading' || update.phase === 'verifying' || update.phase === 'installing';
  const showTrigger =
    update.phase === 'ready' || update.phase === 'available' || isDownloadingPhase;

  if (!showTrigger) {
    return null;
  }

  const targetVersion = formatDisplayVersion(update.version);
  const installedVersion = formatDisplayVersion(currentVersion);

  async function handleRestart() {
    setActionError('');
    setRestarting(true);
    try {
      await restartAppUpdate(beforeRestart);
      setOpen(false);
      pushToast(t('settings.updates_installed_toast', { version: targetVersion }), 'success');
    } catch {
      setActionError(t('updates.save_failed'));
    } finally {
      setRestarting(false);
    }
  }

  async function handleDownload() {
    setActionError('');
    setStartingDownload(true);
    try {
      await startAppUpdateDownload(update.version);
    } catch (err) {
      setActionError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setStartingDownload(false);
    }
  }

  const triggerLabel = isDownloadingPhase
    ? update.phase === 'downloading'
      ? t('updates.header_downloading', { percent: update.percent })
      : t('updates.header_preparing')
    : t('updates.header_btn');

  const progressLabel =
    update.phase === 'downloading'
      ? t('updates.status_downloading', { version: targetVersion, percent: update.percent })
      : update.phase === 'verifying'
        ? t('updates.status_verifying')
        : t('updates.status_installing');

  const disabledHint = !update.canSelfUpdate
    ? update.disabledReason === 'package_manager'
      ? t('settings.updates_disabled_pkg', {
          manager: update.managedBy || 'package manager',
          command: update.managedUpgradeCommand || '',
        })
      : update.disabledReason === 'read_only_install'
        ? t('settings.updates_disabled_readonly')
        : t('settings.updates_disabled_dev')
    : '';

  return (
    <Popover
      open={open}
      onOpenChange={(nextOpen) => {
        setOpen(nextOpen);
        if (!nextOpen) {
          setActionError('');
        }
      }}
    >
      <PopoverTrigger
        render={
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-testid="header-update-btn"
            className="window-no-drag gap-2 border-status-ok/40 bg-status-ok/10 text-foreground hover:bg-status-ok/15"
          />
        }
      >
        {isDownloadingPhase ? (
          <Spinner />
        ) : (
          <>
            <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-status-ok" />
            <HugeiconsIcon
              icon={Download01Icon}
              strokeWidth={2}
              className="size-3.5 text-status-ok"
            />
          </>
        )}
        <span className="tabular-nums">{triggerLabel}</span>
      </PopoverTrigger>

      <PopoverContent
        align="end"
        side="bottom"
        sideOffset={8}
        data-testid="header-update-popover"
        className="flex w-[520px] max-w-[calc(100vw-2rem)] flex-col overflow-hidden p-0"
      >
        <div className="flex items-baseline justify-between gap-3 border-b border-border/70 px-4 py-3">
          <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
            <h2
              data-testid="header-update-title"
              className="text-sm font-semibold tracking-tight text-foreground tabular-nums"
            >
              {t('updates.popover_title', { version: targetVersion })}
            </h2>
            <span
              data-testid="header-update-current-version"
              className="text-xs text-muted-foreground tabular-nums"
            >
              {t('updates.popover_since', { currentVersion: installedVersion })}
            </span>
          </div>
        </div>

        <ScrollArea
          orientation="vertical"
          variant="compact"
          className="max-h-[420px]"
          viewportClassName="px-4 py-4"
        >
          {update.notes ? (
            <ReleaseNotesMarkdown content={update.notes} testId="header-update-notes" />
          ) : (
            <p className="text-xs text-muted-foreground">{t('updates.popover_subtitle')}</p>
          )}
        </ScrollArea>

        {isDownloadingPhase && (
          <div className="flex flex-col gap-2 border-t border-border/70 px-4 py-3">
            <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
              <span className="flex items-center gap-2">
                <Spinner />
                {progressLabel}
              </span>
              <span className="font-mono tabular-nums">{update.percent}%</span>
            </div>
            <Progress value={update.percent} data-testid="header-update-progress" />
          </div>
        )}

        {disabledHint && update.phase === 'available' && (
          <p className="border-t border-border/70 px-4 py-2 text-xs leading-relaxed text-muted-foreground">
            {disabledHint}
          </p>
        )}

        {actionError && (
          <div
            role="alert"
            data-testid="header-update-save-error"
            className="mx-4 mb-3 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
          >
            {actionError}
          </div>
        )}

        <div className="flex items-center justify-between gap-3 border-t border-border/70 bg-muted/20 px-4 py-3">
          <div>
            {update.releaseUrl && (
              <a
                href={update.releaseUrl}
                target="_blank"
                rel="noreferrer"
                data-testid="header-update-release-link"
                className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
              >
                <span>{t('settings.updates_open_release')}</span>
                <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} className="size-3" />
              </a>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              data-testid="header-update-later-btn"
              disabled={restarting}
              onClick={() => setOpen(false)}
            >
              {t('updates.later_btn')}
            </Button>

            {update.phase === 'ready' && (
              <Button
                type="button"
                size="sm"
                data-testid="header-update-restart-btn"
                disabled={restarting}
                onClick={() => void handleRestart()}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('updates.restart_btn')}
              </Button>
            )}

            {update.phase === 'available' && update.canSelfUpdate && (
              <Button
                type="button"
                size="sm"
                data-testid="header-update-download-btn"
                disabled={startingDownload}
                onClick={() => void handleDownload()}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('updates.download_btn')}
              </Button>
            )}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
