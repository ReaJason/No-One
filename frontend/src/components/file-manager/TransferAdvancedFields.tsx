import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import {
  MAX_CHUNK_TIMEOUT_SEC,
  MAX_DIRECT_THRESHOLD_KIB,
  MAX_NODE_AFFINITY_RETRIES,
  MAX_RETRY_BACKOFF_BASE_MS,
  MAX_RETRY_BACKOFF_MAX_MS,
  MAX_SEPARATE_HASH_MIB,
  MIN_CHUNK_TIMEOUT_SEC,
  MIN_DIRECT_THRESHOLD_KIB,
  MIN_NODE_AFFINITY_RETRIES,
  MIN_RETRY_BACKOFF_BASE_MS,
  MIN_RETRY_BACKOFF_MAX_MS,
  MIN_SEPARATE_HASH_MIB,
  clampChunkTimeoutSec,
  clampDirectThresholdKiB,
  clampNodeAffinityRetries,
  clampRetryBackoffBaseMs,
  clampRetryBackoffMaxMs,
  clampSeparateHashMiB,
} from '@/lib/transferSettings';
import type { FileTransferSettings } from '@/types';

interface TransferAdvancedFieldsProps {
  settings: FileTransferSettings;
  onChange: (patch: Partial<FileTransferSettings>) => void;
  compact?: boolean;
  idPrefix: string;
  defaultExpanded?: boolean;
}

export const TransferAdvancedFields: React.FC<TransferAdvancedFieldsProps> = ({
  settings,
  onChange,
  compact = false,
  idPrefix,
  defaultExpanded = false,
}) => {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(defaultExpanded);

  return (
    <div className="flex flex-col gap-2 rounded-md border bg-muted/20 p-3">
      <button
        type="button"
        className="inline-flex w-fit cursor-pointer items-center gap-2 rounded-sm text-xs font-medium text-foreground transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        data-testid={`${idPrefix}-advanced-toggle`}
        aria-expanded={expanded}
        onClick={() => setExpanded((v) => !v)}
      >
        <HugeiconsIcon
          icon={ArrowRight01Icon}
          strokeWidth={2}
          className={cn(
            'size-4 shrink-0 text-muted-foreground transition-transform duration-150',
            expanded && 'rotate-90'
          )}
        />
        <span>{t('xfer.advanced_section_title')}</span>
      </button>

      {expanded && (
        <div
          className="flex flex-col gap-4 border-t pt-3"
          data-testid={`${idPrefix}-advanced-body`}
        >
          {/* Staging Mode & Direct Small-File Fast Path */}
          <div className={cn('grid gap-3', compact ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1')}>
            <Field>
              <FieldLabel id={`${idPrefix}-staging-label`}>
                {t('xfer.remote_staging_label')}
              </FieldLabel>
              <SegmentedControl
                size="sm"
                className="w-fit"
                value={settings.remoteStagingMode}
                data-testid={`${idPrefix}-staging-mode`}
                aria-labelledby={`${idPrefix}-staging-label`}
                onValueChange={(next) => onChange({ remoteStagingMode: next })}
              >
                <SegmentedControlItem value="system_tmp" data-testid={`${idPrefix}-staging-tmp`}>
                  {t('xfer.staging_system_tmp')}
                </SegmentedControlItem>
                <SegmentedControlItem value="target_dir" data-testid={`${idPrefix}-staging-target`}>
                  {t('xfer.staging_target_dir')}
                </SegmentedControlItem>
                <SegmentedControlItem value="custom_dir" data-testid={`${idPrefix}-staging-custom`}>
                  {t('xfer.staging_custom_dir')}
                </SegmentedControlItem>
                <SegmentedControlItem value="in_place" data-testid={`${idPrefix}-staging-inplace`}>
                  {t('xfer.staging_in_place')}
                </SegmentedControlItem>
              </SegmentedControl>
              <FieldDescription>{t('xfer.remote_staging_hint')}</FieldDescription>
            </Field>

            {settings.remoteStagingMode === 'custom_dir' && (
              <Field>
                <FieldLabel htmlFor={`${idPrefix}-remote-temp-dir`}>
                  {t('xfer.remote_temp_dir_label')}
                </FieldLabel>
                <Input
                  id={`${idPrefix}-remote-temp-dir`}
                  size="sm"
                  className="font-mono text-xs"
                  data-testid={`${idPrefix}-remote-temp-dir`}
                  placeholder="/var/tmp/stage"
                  value={settings.remoteTempDir}
                  onChange={(e) => onChange({ remoteTempDir: e.target.value })}
                />
                <FieldDescription>{t('xfer.remote_temp_dir_hint')}</FieldDescription>
              </Field>
            )}
          </div>

          {/* Timeout, Backoff & Thresholds */}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Field>
              <FieldLabel htmlFor={`${idPrefix}-timeout-sec`}>
                {t('xfer.chunk_timeout_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-timeout-sec`}
                  size="sm"
                  type="number"
                  min={MIN_CHUNK_TIMEOUT_SEC}
                  max={MAX_CHUNK_TIMEOUT_SEC}
                  data-testid={`${idPrefix}-timeout-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.chunkTimeoutSec}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_CHUNK_TIMEOUT_SEC) {
                      onChange({ chunkTimeoutSec: clampChunkTimeoutSec(n) });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">s</span>
              </div>
            </Field>

            <Field>
              <FieldLabel htmlFor={`${idPrefix}-backoff-base`}>
                {t('xfer.retry_backoff_base_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-backoff-base`}
                  size="sm"
                  type="number"
                  min={MIN_RETRY_BACKOFF_BASE_MS}
                  max={MAX_RETRY_BACKOFF_BASE_MS}
                  data-testid={`${idPrefix}-backoff-base-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.retryBackoffBaseMs}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_RETRY_BACKOFF_BASE_MS) {
                      const nextBase = clampRetryBackoffBaseMs(n);
                      onChange({
                        retryBackoffBaseMs: nextBase,
                        retryBackoffMaxMs: Math.max(nextBase, settings.retryBackoffMaxMs),
                      });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">ms</span>
              </div>
            </Field>

            <Field>
              <FieldLabel htmlFor={`${idPrefix}-backoff-max`}>
                {t('xfer.retry_backoff_max_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-backoff-max`}
                  size="sm"
                  type="number"
                  min={MIN_RETRY_BACKOFF_MAX_MS}
                  max={MAX_RETRY_BACKOFF_MAX_MS}
                  data-testid={`${idPrefix}-backoff-max-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.retryBackoffMaxMs}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_RETRY_BACKOFF_MAX_MS) {
                      onChange({
                        retryBackoffMaxMs: Math.max(
                          settings.retryBackoffBaseMs,
                          clampRetryBackoffMaxMs(n)
                        ),
                      });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">ms</span>
              </div>
            </Field>

            <Field>
              <FieldLabel htmlFor={`${idPrefix}-separate-hash-mib`}>
                {t('xfer.separate_hash_threshold_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-separate-hash-mib`}
                  size="sm"
                  type="number"
                  min={MIN_SEPARATE_HASH_MIB}
                  max={MAX_SEPARATE_HASH_MIB}
                  data-testid={`${idPrefix}-separate-hash-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.separateHashThresholdMiB}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_SEPARATE_HASH_MIB) {
                      onChange({ separateHashThresholdMiB: clampSeparateHashMiB(n) });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">MiB</span>
              </div>
            </Field>

            <Field>
              <FieldLabel htmlFor={`${idPrefix}-node-affinity-retries`}>
                {t('xfer.node_affinity_retries_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-node-affinity-retries`}
                  size="sm"
                  type="number"
                  min={MIN_NODE_AFFINITY_RETRIES}
                  max={MAX_NODE_AFFINITY_RETRIES}
                  data-testid={`${idPrefix}-affinity-retries-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.nodeAffinityRetries}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= MIN_NODE_AFFINITY_RETRIES) {
                      onChange({ nodeAffinityRetries: clampNodeAffinityRetries(n) });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">
                  {t('fm.chunk_max_retries_unit')}
                </span>
              </div>
            </Field>

            <Field>
              <FieldLabel htmlFor={`${idPrefix}-direct-threshold-kib`}>
                {t('xfer.direct_threshold_label')}
              </FieldLabel>
              <div className="flex items-center gap-2">
                <Input
                  id={`${idPrefix}-direct-threshold-kib`}
                  size="sm"
                  type="number"
                  min={MIN_DIRECT_THRESHOLD_KIB}
                  max={MAX_DIRECT_THRESHOLD_KIB}
                  data-testid={`${idPrefix}-direct-threshold-input`}
                  className="w-24 font-mono text-xs tabular-nums"
                  value={settings.directTransferThresholdKiB}
                  onChange={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= 0) {
                      onChange({ directTransferThresholdKiB: clampDirectThresholdKiB(n) });
                    }
                  }}
                />
                <span className="font-mono text-2xs text-muted-foreground">KiB</span>
              </div>
            </Field>
          </div>

          {/* Toggle switches grid */}
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-verify-per-chunk`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.verify_per_chunk_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-verify-per-chunk`}
                data-testid={`${idPrefix}-verify-per-chunk`}
                checked={settings.verifyPerChunk}
                onCheckedChange={(checked) => onChange({ verifyPerChunk: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-adaptive-downgrade`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.adaptive_downgrade_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-adaptive-downgrade`}
                data-testid={`${idPrefix}-adaptive-downgrade`}
                checked={settings.adaptiveChunkDowngrade}
                onCheckedChange={(checked) => onChange({ adaptiveChunkDowngrade: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-retry-jitter`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.retry_jitter_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-retry-jitter`}
                data-testid={`${idPrefix}-retry-jitter`}
                checked={settings.retryBackoffJitter}
                onCheckedChange={(checked) => onChange({ retryBackoffJitter: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-pin-upload`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.pin_upload_endpoint_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-pin-upload`}
                data-testid={`${idPrefix}-pin-upload`}
                checked={settings.pinUploadEndpoint}
                onCheckedChange={(checked) => onChange({ pinUploadEndpoint: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-preserve-mtime`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.preserve_mtime_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-preserve-mtime`}
                data-testid={`${idPrefix}-preserve-mtime`}
                checked={settings.preserveMtime}
                onCheckedChange={(checked) => onChange({ preserveMtime: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-3 rounded-md border bg-background px-3 py-2">
              <FieldLabel
                htmlFor={`${idPrefix}-persist-restart`}
                className="cursor-pointer text-xs font-normal"
              >
                {t('xfer.persist_restart_label')}
              </FieldLabel>
              <Switch
                id={`${idPrefix}-persist-restart`}
                data-testid={`${idPrefix}-persist-restart`}
                checked={settings.persistPartOnRestart}
                onCheckedChange={(checked) => onChange({ persistPartOnRestart: checked })}
              />
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
