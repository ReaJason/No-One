import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Copy01Icon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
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
        <div className="grid grid-cols-1 gap-4 text-xs md:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="text-caption font-medium text-muted-foreground">
              {t('xfer.detail_remote_path')}
            </div>
            <div className="flex items-start gap-2">
              <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-caption text-foreground">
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
              <div className="text-caption font-medium text-muted-foreground">
                {t('xfer.detail_local_path')}
              </div>
              <div className="flex items-start gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-caption text-foreground">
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

          <div className="flex min-w-0 flex-col gap-2">
            <div className="text-caption font-medium text-muted-foreground">
              {t('xfer.detail_timing')}
            </div>
            <PropertyList>
              <PropertyItem
                label={t('xfer.detail_created')}
                valueClassName="font-mono text-caption tabular-nums"
              >
                {formatLocalDateTime(task.created_at)}
              </PropertyItem>
              {task.started_at && (
                <PropertyItem
                  label={t('xfer.detail_started')}
                  valueClassName="font-mono text-caption tabular-nums"
                >
                  {formatLocalDateTime(task.started_at)}
                </PropertyItem>
              )}
              {task.finished_at && (
                <PropertyItem
                  label={t('xfer.detail_finished')}
                  valueClassName="font-mono text-caption tabular-nums"
                >
                  {formatLocalDateTime(task.finished_at)}
                </PropertyItem>
              )}
              {duration && (
                <PropertyItem
                  label={t('xfer.detail_duration')}
                  valueClassName="font-mono text-caption tabular-nums text-muted-foreground"
                >
                  {duration}
                </PropertyItem>
              )}
            </PropertyList>
          </div>

          <div className="flex min-w-0 flex-col gap-2">
            <PropertyList>
              <PropertyItem
                label={t('xfer.detail_task_id')}
                valueClassName="font-mono text-caption break-all select-text"
              >
                {task.id}
              </PropertyItem>
              <PropertyItem
                label={t('xfer.detail_chunk_policy')}
                valueClassName="font-mono text-caption tabular-nums"
              >
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span>{formatChunkSize(task.chunk_size)}</span>
                  <span aria-hidden="true" className="text-border">
                    ·
                  </span>
                  <span>{algoLabel}</span>
                  {typeof task.chunk_max_retries === 'number' && (
                    <>
                      <span aria-hidden="true" className="text-border">
                        ·
                      </span>
                      <span>
                        {task.chunk_max_retries > 0
                          ? t('xfer.config_retries_badge', { count: task.chunk_max_retries })
                          : t('xfer.config_retries_off')}
                      </span>
                    </>
                  )}
                  {(task.resume_offset || 0) > 0 && (
                    <>
                      <span aria-hidden="true" className="text-border">
                        ·
                      </span>
                      <span>
                        {t('xfer.resumable_badge', {
                          offset: fmtSize(task.resume_offset || 0, false),
                        })}
                      </span>
                    </>
                  )}
                </div>
              </PropertyItem>
            </PropertyList>
          </div>

          {fullDigest && (
            <div className="flex flex-col gap-1 md:col-span-2">
              <div className="text-caption font-medium text-muted-foreground">
                {t('xfer.detail_checksum')} ({algoLabel})
              </div>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-caption text-status-ok">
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
              <div className="flex items-center gap-1 text-caption font-medium text-destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
                <span>{t('xfer.detail_error')}</span>
                {task.error_code && (
                  <code className="select-text rounded-sm bg-destructive/10 px-1 font-mono text-caption text-destructive">
                    {task.error_code}
                  </code>
                )}
              </div>
              {task.error_message && (
                <pre className="select-text whitespace-pre-wrap break-all rounded-sm bg-destructive/5 px-2 py-2 font-mono text-caption leading-relaxed text-destructive">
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
