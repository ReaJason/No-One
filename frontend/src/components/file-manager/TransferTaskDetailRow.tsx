import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Copy01Icon } from '@hugeicons/core-free-icons';

import { fmtSize } from '@/components/file-manager/pathUtils';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import { formatChunkRange, formatChunkSize, formatTransferDuration } from '@/lib/transferSettings';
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
  const chunkEvents = task.chunk_events ?? [];

  const chunkLabel =
    task.random_chunk_size && task.min_chunk_size && task.max_chunk_size
      ? formatChunkRange(task.min_chunk_size, task.max_chunk_size)
      : formatChunkSize(task.chunk_size);

  const policyTags: string[] = [];
  if (task.transport_mode === 'force_unary') {
    policyTags.push(t('xfer.transport_force_unary'));
  }
  if (task.delay_enabled && (task.max_delay_ms || 0) > 0) {
    policyTags.push(`${task.min_delay_ms || 0}~${task.max_delay_ms || 0}ms`);
  }
  if ((task.max_rate_kibps || 0) > 0) {
    policyTags.push(`${task.max_rate_kibps} KiB/s`);
  }
  if (task.verify_per_chunk) {
    policyTags.push(t('xfer.badge_per_chunk_md5'));
  }
  if (task.remote_staging_mode && task.remote_staging_mode !== 'system_tmp') {
    policyTags.push(task.remote_staging_mode);
  }
  if (task.conflict_policy && task.conflict_policy !== 'ask') {
    policyTags.push(`${t('xfer.conflict_policy_short')}: ${task.conflict_policy}`);
  }
  if (task.preserve_mtime) {
    policyTags.push(t('xfer.badge_preserve_mtime'));
  }
  if (task.persist_part_on_restart) {
    policyTags.push(t('xfer.badge_persist_restart'));
  }
  if ((task.effective_split_cap_bytes || 0) > 0) {
    policyTags.push(
      t('xfer.badge_split_cap', { cap: formatChunkSize(task.effective_split_cap_bytes || 0) })
    );
  }
  if ((task.node_affinity_mismatches || 0) > 0) {
    policyTags.push(t('xfer.badge_node_mismatches', { count: task.node_affinity_mismatches || 0 }));
  }

  return (
    <TableRow className="bg-muted/20 hover:bg-muted/20" data-testid={`xfer-detail-${task.id}`}>
      <TableCell colSpan={colSpan} className="p-3 whitespace-normal">
        <div className="grid grid-cols-1 gap-4 text-xs md:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="text-2xs font-medium text-muted-foreground">
              {t('xfer.detail_remote_path')}
            </div>
            <div className="flex items-start gap-2">
              <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-2xs text-foreground">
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
              <div className="text-2xs font-medium text-muted-foreground">
                {t('xfer.detail_local_path')}
              </div>
              <div className="flex items-start gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-2xs text-foreground">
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
            <div className="text-2xs font-medium text-muted-foreground">
              {t('xfer.detail_timing')}
            </div>
            <PropertyList>
              <PropertyItem
                label={t('xfer.detail_created')}
                valueClassName="font-mono text-2xs tabular-nums"
              >
                {formatLocalDateTime(task.created_at)}
              </PropertyItem>
              {task.started_at && (
                <PropertyItem
                  label={t('xfer.detail_started')}
                  valueClassName="font-mono text-2xs tabular-nums"
                >
                  {formatLocalDateTime(task.started_at)}
                </PropertyItem>
              )}
              {task.finished_at && (
                <PropertyItem
                  label={t('xfer.detail_finished')}
                  valueClassName="font-mono text-2xs tabular-nums"
                >
                  {formatLocalDateTime(task.finished_at)}
                </PropertyItem>
              )}
              {duration && (
                <PropertyItem
                  label={t('xfer.detail_duration')}
                  valueClassName="font-mono text-2xs tabular-nums text-muted-foreground"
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
                valueClassName="font-mono text-2xs break-all select-text"
              >
                {task.id}
              </PropertyItem>
              <PropertyItem
                label={t('xfer.detail_chunk_policy')}
                valueClassName="font-mono text-2xs tabular-nums"
              >
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span>{chunkLabel}</span>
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
            {policyTags.length > 0 && (
              <div
                className="flex flex-wrap items-center gap-1"
                data-testid={`xfer-policy-tags-${task.id}`}
              >
                {policyTags.map((tag) => (
                  <Badge key={tag} variant="outline" className="h-5 px-2 font-mono text-2xs">
                    {tag}
                  </Badge>
                ))}
              </div>
            )}
          </div>

          {fullDigest && (
            <div className="flex flex-col gap-1 md:col-span-2">
              <div className="text-2xs font-medium text-muted-foreground">
                {t('xfer.detail_checksum')} ({algoLabel})
              </div>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 select-text break-all rounded-sm bg-muted/50 px-2 py-1 font-mono text-2xs text-status-ok">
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

          {chunkEvents.length > 0 && (
            <div className="flex flex-col gap-2 md:col-span-2">
              <div className="text-2xs font-medium text-muted-foreground">
                {t('xfer.detail_chunk_telemetry', { count: chunkEvents.length })}
              </div>
              <ScrollArea
                className="max-h-48 rounded-md border bg-background"
                viewportClassName="pb-4"
              >
                <Table
                  data-testid={`xfer-chunks-table-${task.id}`}
                  className="w-full"
                  containerClassName="overflow-visible"
                >
                  <TableHeader>
                    <TableRow className="hover:bg-transparent">
                      <TableHead className="w-12">#</TableHead>
                      <TableHead>{t('xfer.chunk_col_offset')}</TableHead>
                      <TableHead align="end">{t('xfer.chunk_col_size')}</TableHead>
                      <TableHead align="end">{t('xfer.chunk_col_delay')}</TableHead>
                      <TableHead align="end">{t('xfer.chunk_col_duration')}</TableHead>
                      <TableHead>{t('xfer.chunk_col_status')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {chunkEvents.map((ev, idx) => (
                      <TableRow key={`${ev.index}-${ev.offset}-${idx}`}>
                        <TableCell className="font-mono text-2xs tabular-nums">
                          {ev.index}
                        </TableCell>
                        <TableCell className="font-mono text-2xs tabular-nums">
                          {fmtSize(ev.offset, false)}
                        </TableCell>
                        <TableCell align="end" className="font-mono text-2xs tabular-nums">
                          {formatChunkSize(ev.size)}
                        </TableCell>
                        <TableCell align="end" className="font-mono text-2xs tabular-nums">
                          {ev.delay_ms ? `${ev.delay_ms}ms` : '—'}
                        </TableCell>
                        <TableCell align="end" className="font-mono text-2xs tabular-nums">
                          {ev.duration_ms !== undefined ? `${ev.duration_ms}ms` : '—'}
                        </TableCell>
                        <TableCell className="font-mono text-2xs">
                          <Badge
                            variant={
                              ev.status === 'ok'
                                ? 'outline'
                                : ev.status === 'failed'
                                  ? 'destructive'
                                  : 'secondary'
                            }
                            className="h-5 px-2 font-mono text-2xs"
                          >
                            {ev.status}
                          </Badge>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </ScrollArea>
            </div>
          )}

          {(task.error_code || task.error_message) && (
            <div className="flex flex-col gap-1 md:col-span-2">
              <div className="flex items-center gap-1 text-2xs font-medium text-destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
                <span>{t('xfer.detail_error')}</span>
                {task.error_code && (
                  <code className="select-text rounded-sm bg-destructive/10 px-1 font-mono text-2xs text-destructive">
                    {task.error_code}
                  </code>
                )}
              </div>
              {task.error_message && (
                <pre className="select-text whitespace-pre-wrap break-all rounded-sm bg-destructive/5 px-2 py-2 font-mono text-2xs leading-relaxed text-destructive">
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
