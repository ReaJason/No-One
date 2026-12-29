import { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowUpRight01Icon,
  Copy01Icon,
  Download01Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { classifyError, formatErrorMessage } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { ReleaseNotesMarkdown } from '@/components/ReleaseNotesMarkdown';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { restartAppUpdate, startAppUpdateDownload, useAppUpdate } from '@/lib/appUpdateStore';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatDisplayVersion, isSafeHttpUrl } from '@/lib/releaseNotesMarkdown';
import { postSyncMessage } from '@/lib/windowSync';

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
  const isErrorPhase =
    update.phase === 'error' && (update.hasAvailableUpdate || Boolean(update.version));
  const showTrigger =
    update.phase === 'ready' || update.phase === 'available' || isDownloadingPhase || isErrorPhase;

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
      postSyncMessage({ type: 'app-update-changed' });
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
      postSyncMessage({ type: 'app-update-changed' });
    } catch (err) {
      setActionError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setStartingDownload(false);
    }
  }

  async function handleCopyUpgradeCommand() {
    if (!update.managedUpgradeCommand) return;
    if (await copyText(update.managedUpgradeCommand)) {
      pushToast(t('common.copied'), 'success', 1800);
    }
  }

  const triggerLabel = isDownloadingPhase
    ? update.phase === 'downloading'
      ? t('updates.header_downloading', { percent: update.percent })
      : t('updates.header_preparing')
    : update.phase === 'ready'
      ? targetVersion
        ? t('updates.header_ready_version', { version: targetVersion })
        : t('updates.header_ready')
      : isErrorPhase
        ? t('updates.header_error')
        : targetVersion
          ? t('updates.header_available_version', { version: targetVersion })
          : t('updates.header_btn');

  const triggerToneClass =
    update.phase === 'ready'
      ? 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg hover:bg-status-ok/20'
      : isErrorPhase
        ? 'border-status-danger-border bg-status-danger-subtle text-status-danger-fg hover:bg-destructive/15'
        : 'border-border bg-background text-foreground hover:bg-muted/70';

  const progressLabel =
    update.phase === 'downloading'
      ? update.totalBytes > 0
        ? t('settings.updates_downloading_bytes', {
            version: targetVersion,
            downloaded: formatBytes(update.downloadedBytes),
            total: formatBytes(update.totalBytes),
            percent: update.percent,
          })
        : t('updates.status_downloading', { version: targetVersion, percent: update.percent })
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

  const effectiveError = actionError || (isErrorPhase ? update.error : '');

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
            data-phase={update.phase}
            className={cn('window-no-drag gap-2', triggerToneClass)}
          />
        }
      >
        {isDownloadingPhase ? (
          <Spinner />
        ) : update.phase === 'ready' ? (
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-ok" />
        ) : isErrorPhase ? (
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-destructive" />
        ) : (
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-primary" />
        )}
        <span className="tabular-nums">{triggerLabel}</span>
      </PopoverTrigger>

      <PopoverContent
        align="end"
        side="bottom"
        sideOffset={6}
        data-testid="header-update-popover"
        className="window-no-drag flex w-[400px] max-w-[calc(100vw-2rem)] flex-col overflow-hidden rounded-xl p-0 shadow-xl"
      >
        <div className="flex items-start justify-between gap-3 border-b border-border/70 px-4 py-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2
              data-testid="header-update-title"
              className="font-heading text-xs font-semibold text-foreground tabular-nums"
            >
              {t('updates.popover_title', { version: targetVersion })}
            </h2>
            <span
              data-testid="header-update-current-version"
              className="text-2xs text-muted-foreground tabular-nums"
            >
              {t('updates.popover_since', { currentVersion: installedVersion })}
            </span>
          </div>
          {update.signed && (
            <Badge variant="success" className="rounded-full text-3xs">
              <span>{t('settings.updates_signed_badge')}</span>
            </Badge>
          )}
        </div>

        <ScrollArea
          orientation="vertical"
          variant="compact"
          className="max-h-72"
          viewportClassName="px-4 py-3"
        >
          {update.notes ? (
            <ReleaseNotesMarkdown content={update.notes} testId="header-update-notes" />
          ) : (
            <p className="text-xs text-muted-foreground">{t('updates.popover_subtitle')}</p>
          )}
        </ScrollArea>

        {isDownloadingPhase && (
          <div className="flex flex-col gap-2 border-t border-border/70 px-4 py-2">
            <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
              <span className="flex min-w-0 items-center gap-2">
                <Spinner />
                <span className="truncate">{progressLabel}</span>
              </span>
              <span className="shrink-0 font-mono tabular-nums">{update.percent}%</span>
            </div>
            <Progress value={update.percent} data-testid="header-update-progress" />
          </div>
        )}

        {disabledHint && (update.phase === 'available' || isErrorPhase) && (
          <p className="border-t border-border/70 bg-muted/20 px-4 py-2 text-2xs leading-relaxed text-muted-foreground">
            {disabledHint}
          </p>
        )}

        {effectiveError && (
          <div
            role="alert"
            data-testid="header-update-save-error"
            className="border-t border-destructive/30 bg-destructive/10 px-4 py-2 text-2xs text-destructive"
          >
            {effectiveError}
          </div>
        )}

        <div className="flex items-center justify-between gap-3 border-t border-border/70 bg-muted/25 px-4 py-2">
          <div>
            {isSafeHttpUrl(update.releaseUrl) && (
              <a
                href={update.releaseUrl.trim()}
                target="_blank"
                rel="noreferrer"
                data-testid="header-update-release-link"
                className="inline-flex items-center gap-1 text-2xs font-medium text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline"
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
              size="xs"
              data-testid="header-update-later-btn"
              disabled={restarting}
              className="text-muted-foreground hover:text-foreground"
              onClick={() => setOpen(false)}
            >
              {t('updates.later_btn')}
            </Button>

            {update.phase === 'ready' && (
              <Button
                type="button"
                size="xs"
                data-testid="header-update-restart-btn"
                disabled={restarting}
                onClick={() => void handleRestart()}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('updates.restart_btn')}
              </Button>
            )}

            {(update.phase === 'available' || isErrorPhase) && update.canSelfUpdate && (
              <Button
                type="button"
                size="xs"
                data-testid="header-update-download-btn"
                disabled={startingDownload}
                onClick={() => void handleDownload()}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {isErrorPhase ? t('updates.retry_btn') : t('updates.download_btn')}
              </Button>
            )}

            {(update.phase === 'available' || isErrorPhase) &&
              !update.canSelfUpdate &&
              update.managedUpgradeCommand && (
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  data-testid="header-update-copy-cmd-btn"
                  onClick={() => void handleCopyUpgradeCommand()}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('updates.copy_upgrade_cmd')}
                </Button>
              )}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
