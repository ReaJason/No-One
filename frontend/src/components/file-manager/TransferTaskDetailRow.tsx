import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Copy01Icon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { TableCell, TableRow } from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import { formatChunkSize, formatTransferDuration } from '@/lib/transferSettings';
import { fmtSize } from '@/components/file-manager/pathUtils';
import type { FileTransferTask } from '@/types';

interface Props {
  task: FileTransferTask;
  colSpan: number;
  algoLabel: string;
}

export const TransferTaskDetailRow: React.FC<Props> = ({ task, colSpan, algoLabel }) => {
  const { t } = useI18n();
  const remoteTarget = task.resolved_remote_path || task.remote_path;
  const duration = formatTransferDuration(task.started_at, task.finished_at);
  const fullDigest = task.checksum || task.sha256 || task.md5 || '';

  return (
    <TableRow className="bg-muted/20 hover:bg-muted/20" data-testid={`xfer-detail-${task.id}`}>
      <TableCell colSpan={colSpan} className="p-3 whitespace-normal">
        <div className="grid grid-cols-1 gap-3 text-xs md:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="text-[11px] font-medium text-muted-foreground">
              {t('xfer.detail_remote_path')}
            </div>
            <div className="flex items-start gap-2">
              <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-[11px] text-foreground">
                {remoteTarget}
              </code>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('common.copy_path')}
                onClick={async () => {
                  if (await copyText(remoteTarget)) {
                    pushToast(t('fm.toast_copied_path'), 'success');
                  }
                }}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              </Button>
            </div>
          </div>

          {task.local_path && (
            <div className="flex min-w-0 flex-col gap-1">
              <div className="text-[11px] font-medium text-muted-foreground">
                {t('xfer.detail_local_path')}
              </div>
              <div className="flex items-start gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-[11px] text-foreground">
                  {task.local_path}
                </code>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('xfer.copy_local_path')}
                  onClick={async () => {
                    if (await copyText(task.local_path || '')) {
                      pushToast(t('xfer.toast_copied_local_path'), 'success');
                    }
                  }}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                </Button>
              </div>
            </div>
          )}

          <div className="flex min-w-0 flex-col gap-1">
            <div className="text-[11px] font-medium text-muted-foreground">
              {t('xfer.detail_timing')}
            </div>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] tabular-nums text-foreground">
              <span>
                {t('xfer.detail_created')}: {formatLocalDateTime(task.created_at)}
              </span>
              {task.started_at && (
                <span>
                  {t('xfer.detail_started')}: {formatLocalDateTime(task.started_at)}
                </span>
              )}
              {task.finished_at && (
                <span>
                  {t('xfer.detail_finished')}: {formatLocalDateTime(task.finished_at)}
                </span>
              )}
              {duration && (
                <span className="text-muted-foreground">
                  {t('xfer.detail_duration')}: {duration}
                </span>
              )}
            </div>
          </div>

          <div className="flex min-w-0 flex-col gap-1">
            <div className="text-[11px] font-medium text-muted-foreground">
              {t('xfer.detail_chunk_policy')}
            </div>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] tabular-nums text-foreground">
              <span>
                {t('xfer.detail_task_id')}: <span className="select-text">{task.id}</span>
              </span>
              <span>{formatChunkSize(task.chunk_size)}</span>
              <span>{algoLabel}</span>
              {typeof task.chunk_max_retries === 'number' && (
                <span>
                  {task.chunk_max_retries > 0
                    ? t('xfer.config_retries_badge', { count: task.chunk_max_retries })
                    : t('xfer.config_retries_off')}
                </span>
              )}
              {(task.resume_offset || 0) > 0 && (
                <span>
                  {t('xfer.resumable_badge', {
                    offset: fmtSize(task.resume_offset || 0, false),
                  })}
                </span>
              )}
            </div>
          </div>

          {fullDigest && (
            <div className="flex flex-col gap-1 md:col-span-2">
              <div className="text-[11px] font-medium text-muted-foreground">
                {t('xfer.detail_checksum')} ({algoLabel})
              </div>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-[11px] text-status-ok">
                  {fullDigest}
                </code>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('xfer.copy_checksum', { algo: algoLabel })}
                  onClick={async () => {
                    if (await copyText(fullDigest)) {
                      pushToast(t('xfer.toast_copied_checksum'), 'success');
                    }
                  }}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                </Button>
              </div>
            </div>
          )}

          {(task.error_code || task.error_message) && (
            <div className="flex flex-col gap-1 md:col-span-2">
              <div className="flex items-center gap-1 text-[11px] font-medium text-destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-3.5" />
                <span>{t('xfer.detail_error')}</span>
                {task.error_code && (
                  <code className="select-text rounded-sm bg-destructive/10 px-1 font-mono text-[11px] text-destructive">
                    {task.error_code}
                  </code>
                )}
              </div>
              {task.error_message && (
                <pre className="select-text whitespace-pre-wrap break-all rounded-sm border border-destructive/30 bg-destructive/5 px-2 py-2 font-mono text-[11px] leading-relaxed text-destructive">
                  {task.error_message}
                </pre>
              )}
            </div>
          )}
        </div>
      </TableCell>
    </TableRow>
  );
};
